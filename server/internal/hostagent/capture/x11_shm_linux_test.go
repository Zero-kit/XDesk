//go:build linux && !android

package capture

import (
	"bytes"
	"os"
	"testing"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shm"
	"github.com/jezek/xgb/xproto"
)

func testX11Frames(t testing.TB) *x11Frames {
	t.Helper()
	display := os.Getenv("XDESK_TEST_X11_DISPLAY")
	if display == "" {
		t.Skip("requires an isolated, static 24-bit Xvfb")
	}
	t.Setenv("DISPLAY", display)
	conn, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	screen := xproto.Setup(conn).DefaultScreen(conn)
	x := &x11Frames{conn: conn, root: xproto.Drawable(screen.Root), w: screen.WidthInPixels, h: screen.HeightInPixels}
	t.Cleanup(x.close)
	return x
}

func TestX11SharedFrame(t *testing.T) {
	x := testX11Frames(t)
	t.Setenv("XDESK_X11_SHM", "0")
	x.open()
	if x.pixels != nil {
		t.Fatal("forced fallback ignored")
	}
	want, err := x.read()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDESK_X11_SHM", "1")
	x.open()
	if os.Getenv("XDESK_TEST_NO_SHM") == "1" {
		if x.pixels != nil {
			t.Fatal("unexpected SHM support")
		}
	} else {
		if x.pixels == nil {
			t.Fatal("MIT-SHM attach failed")
		}
		for i := 0; i < 3; i++ {
			got, err := x.read()
			if err != nil || x.pixels == nil || !bytes.Equal(got, want) {
				t.Fatalf("frame %d differs: %v", i, err)
			}
		}
		// Simulate losing the segment after negotiation.
		if err := shm.DetachChecked(x.conn, x.seg).Check(); err != nil {
			t.Fatal(err)
		}
	}
	got, err := x.read()
	if err != nil || x.pixels != nil || !bytes.Equal(got, want) {
		t.Fatalf("fallback failed: %v", err)
	}
}

func BenchmarkX11Frames(b *testing.B) {
	for _, mode := range []string{"0", "1"} {
		b.Run("shm="+mode, func(b *testing.B) {
			x := testX11Frames(b)
			b.Setenv("XDESK_X11_SHM", mode)
			x.open()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := x.read(); err != nil {
					b.Fatal(err)
				}
			}
			if mode == "1" && x.pixels == nil {
				b.Fatal("unexpected fallback")
			}
		})
	}
}
