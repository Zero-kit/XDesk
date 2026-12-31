//go:build !windows && !(darwin && cgo)

package hostagent

import (
	"context"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"xdesk/server/internal/linuxclipboard"
)

var linuxTypeTextMu sync.Mutex

func linuxTypeTextTimeout(text string) time.Duration {
	return min(120*time.Second, max(2*time.Second, time.Duration(utf8.RuneCountInString(text))*25*time.Millisecond))
}

// InjectText types text via xdotool on Linux X11 sessions.
func InjectText(text string) {
	if runtime.GOOS != "linux" || os.Getenv("DISPLAY") == "" || text == "" {
		return
	}
	linuxTypeTextMu.Lock()
	defer linuxTypeTextMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), linuxTypeTextTimeout(text))
	defer cancel()
	_ = exec.CommandContext(ctx, "xdotool", "type", "--clearmodifiers", "--delay", "12", "--", text).Run()
}

// X11 has no additional cursor tracking state to clear after targeted releases.
func ResetInputState() {}

func displayGPU() string { return "" }

func PrimaryScreenInfo() (int, int)                { d := xDisplay(); return d.Width, d.Height }
func PrimaryRefreshRate() int                      { return xDisplay().RefreshRate }
func SetVirtualDisplay(_ bool, _, _, _ int) uint32 { return 0 }
func ListDisplays() []DisplayInfo {
	if d := xDisplay(); d.Width > 0 {
		return []DisplayInfo{d}
	}
	return []DisplayInfo{}
}

func clipboardCommand(ctx context.Context, write bool) *exec.Cmd {
	switch runtime.GOOS {
	case "darwin":
		if write {
			return exec.CommandContext(ctx, "pbcopy")
		}
		return exec.CommandContext(ctx, "pbpaste")
	case "linux":
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			if write {
				return exec.CommandContext(ctx, "wl-copy", "--type", "text/plain;charset=utf-8")
			}
			return exec.CommandContext(ctx, "wl-paste", "--no-newline", "--type", "text")
		}
		if os.Getenv("DISPLAY") != "" {
			mode := "-out"
			if write {
				mode = "-in"
			}
			return exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-target", "UTF8_STRING", mode)
		}
	}
	return nil
}

func WriteClipboardText(text string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if cmd := clipboardCommand(ctx, true); cmd != nil {
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run() == nil
	}
	return false
}

// Command-line X11 and Wayland tools do not expose a shared change counter.
func clipboardRevision() uint64 { return 0 }

func ReadClipboardText() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if cmd := clipboardCommand(ctx, false); cmd != nil {
		return readClipboardCommand(ctx, cmd)
	}
	return ""
}

// Leave room for JSON escaping inside the 1 MiB QUIC control frame.
const maxClipboardTextBytes = 128 << 10

func readClipboardCommand(ctx context.Context, cmd *exec.Cmd) string {
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return ""
	}
	stop := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stop()
	text, err := io.ReadAll(io.LimitReader(stdout, maxClipboardTextBytes+1))
	if err != nil || len(text) > maxClipboardTextBytes {
		_ = stdout.Close()
		_ = cmd.Process.Kill()
	}
	if waitErr := cmd.Wait(); waitErr != nil || err != nil || len(text) > maxClipboardTextBytes || ctx.Err() != nil {
		return ""
	}
	return string(text)
}

func ReadClipboardImagePNG() ([]byte, bool) {
	return linuxclipboard.ReadPNG()
}

func WriteClipboardImagePNG(pngBytes []byte) bool {
	return linuxclipboard.WritePNG(pngBytes)
}

func displayEvents() func()                  { return func() {} }
func displayEpoch() uint64                   { return 0 }
func displaySnapshot() ([]DisplayInfo, bool) { return ListDisplays(), false }
