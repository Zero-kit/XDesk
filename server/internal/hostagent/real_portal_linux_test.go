package hostagent

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Use a disposable Wayland session (e.g. headless Sway and the wlr portal).
// This opens a real screen share on the current compositor.
func TestWaylandPortalRealPipeWire(t *testing.T) {
	if os.Getenv("XDESK_TEST_REAL_PORTAL") != "1" {
		t.Skip("set XDESK_TEST_REAL_PORTAL=1 in a disposable Wayland desktop")
	}
	for _, tc := range []struct{ name, toggle string }{{"python_gio", "0"}, {"godbus", "1"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDESK_WAYLAND_GODBUS", tc.toggle)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			start := time.Now()
			p, err := openWaylandPortal(ctx, true)
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			t.Logf("portal setup: %s, node: %d, cursor mode: %d, input mask: %d", time.Since(start), p.node, p.cursorMode, p.granted)
			for attempt := range 2 {
				fd, err := p.PipewireFD()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := unix.Getpeername(int(fd.Fd())); err != nil {
					_ = fd.Close()
					t.Fatalf("portal returned an unconnected PipeWire socket: %v", err)
				}
				if attempt != 0 || os.Getenv("XDESK_TEST_PORTAL_FRAMES") != "1" {
					_ = fd.Close()
					continue
				}
				cmd := exec.CommandContext(ctx, "gst-launch-1.0", "-q", "pipewiresrc", "fd=3", "path="+
					strconv.FormatUint(uint64(p.node), 10), "num-buffers=1",
					"stream-properties=props,media.type=Video,media.category=Capture,media.role=Screen",
					"!", "video/x-raw", "!", "fakesink", "sync=false")
				cmd.ExtraFiles = []*os.File{fd}
				out, err := cmd.CombinedOutput()
				_ = fd.Close()
				if err != nil {
					t.Fatalf("reading authorized PipeWire frame: %v (%s)", err, out)
				}
			}
		})
	}
}

func TestWaylandPortalBackendSelection(t *testing.T) {
	for _, tc := range []struct {
		mode         string
		native, want bool
	}{
		{"", false, false}, {"", true, true},
		{"0", true, false}, {"1", false, true},
	} {
		t.Setenv("XDESK_WAYLAND_GODBUS", tc.mode)
		if got := directWaylandPortal(tc.native); got != tc.want {
			t.Errorf("mode=%q native=%v got %v", tc.mode, tc.native, got)
		}
	}
}
