//go:build linux && !android

package hostagent

import (
	"bufio"
	"context"
	"os"
	"os/exec"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

func clipboardEvents(ctx context.Context, mode string) <-chan struct{} {
	events := make(chan struct{}, 1)
	go func() {
		defer close(events)
		notify := func() {
			select {
			case events <- struct{}{}:
			default:
			}
		}
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			if mode == "text_image" {
				_, copyErr := exec.LookPath("wl-copy")
				_, xclipErr := exec.LookPath("xclip")
				if copyErr != nil && xclipErr == nil {
					// PNG reads fall back to X11 while text still uses Wayland.
					// No single watcher can cover both clipboards.
					return
				}
			}
			watchWaylandClipboard(ctx, mode, notify)
		} else if os.Getenv("DISPLAY") != "" {
			watchX11Clipboard(ctx, notify)
		}
	}()
	return events
}

func watchWaylandClipboard(ctx context.Context, mode string, notify func()) {
	// The command emits a marker rather than reading clipboard bytes into
	// this pipe. The normal reader still enforces its format and size limits.
	var args []string
	if mode == "text_only" {
		args = append(args, "--type", "text")
	}
	args = append(args, "--watch", "/bin/sh", "-c", `case "${CLIPBOARD_STATE:-data}" in data) printf '\n';; esac`)
	cmd := exec.CommandContext(ctx, "wl-paste", args...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	defer pipe.Close()
	if err := cmd.Start(); err != nil {
		return
	}
	scanner := bufio.NewScanner(pipe)
	for scanner.Scan() {
		notify()
	}
	_ = cmd.Wait()
}

func watchX11Clipboard(ctx context.Context, notify func()) {
	conn, err := xgb.NewConn()
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, conn.Close)
	defer stop()
	if xfixes.Init(conn) != nil {
		return
	}
	if _, err := xfixes.QueryVersion(conn, 2, 0).Reply(); err != nil {
		return
	}
	setup := xproto.Setup(conn)
	if conn.DefaultScreen < 0 || conn.DefaultScreen >= len(setup.Roots) {
		return
	}
	root := setup.DefaultScreen(conn).Root
	const selection = "CLIPBOARD"
	atom, err := xproto.InternAtom(conn, false, uint16(len(selection)), selection).Reply()
	if err != nil || atom.Atom == 0 {
		return
	}
	const mask = xfixes.SelectionEventMaskSetSelectionOwner |
		xfixes.SelectionEventMaskSelectionWindowDestroy | xfixes.SelectionEventMaskSelectionClientClose
	if err := xfixes.SelectSelectionInputChecked(conn, root, atom.Atom, mask).Check(); err != nil {
		return
	}
	readX11ClipboardEvents(ctx, conn.WaitForEvent, notify)
}

func readX11ClipboardEvents(ctx context.Context, wait func() (xgb.Event, xgb.Error), notify func()) {
	for ctx.Err() == nil {
		event, err := wait()
		if err != nil {
			// XGB queues protocol errors alongside events. Only a closed
			// event channel produces a nil event with no error.
			continue
		}
		if event == nil || ctx.Err() != nil {
			return
		}
		if _, ok := event.(xfixes.SelectionNotifyEvent); ok {
			notify()
		}
	}
}
