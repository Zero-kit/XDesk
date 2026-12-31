package hostagent

import (
	"os"
	"os/exec"
	"testing"

	"github.com/jezek/xgb/randr"
)

func TestXModeRefreshRate(t *testing.T) {
	mode := randr.ModeInfo{DotClock: 148500000, Htotal: 2200, Vtotal: 1125}
	for _, tc := range []struct {
		flags uint32
		want  int
	}{{0, 60}, {randr.ModeFlagInterlace, 120}, {randr.ModeFlagDoubleScan, 30}} {
		mode.ModeFlags = tc.flags
		if got := xModeRefreshRate(mode); got != tc.want {
			t.Fatalf("flags %d: got %d want %d", tc.flags, got, tc.want)
		}
	}
	mode.Htotal = 0
	if got := xModeRefreshRate(mode); got != 0 {
		t.Fatalf("missing modeline timing produced %d Hz", got)
	}
}

func TestNativeX11Display(t *testing.T) {
	display := os.Getenv("XDESK_TEST_X11_DISPLAY")
	if display == "" {
		t.Skip("set XDESK_TEST_X11_DISPLAY to a dedicated Xvfb display")
	}
	t.Setenv("DISPLAY", display)
	info := xDisplay()
	if info.ID != 1 || info.Name == "" || info.Width <= 0 || info.Height <= 0 {
		t.Fatalf("missing active RandR output: %+v", info)
	}
	width, height := PrimaryScreenInfo()
	if width != info.Width || height != info.Height {
		t.Fatalf("primary display changed: %dx%d vs %+v", width, height, info)
	}
	t.Logf("output %q %dx%d at %d Hz", info.Name, width, height, info.RefreshRate)
}

func BenchmarkX11DisplayProbe(b *testing.B) {
	display := os.Getenv("XDESK_TEST_X11_DISPLAY")
	if display == "" {
		b.Skip("set XDESK_TEST_X11_DISPLAY to compare live X11 queries")
	}
	b.Setenv("DISPLAY", display)
	b.Run("xrandr_command", func(b *testing.B) {
		for range b.N {
			if _, err := exec.Command("xrandr", "--current").Output(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("xgb_randr", func(b *testing.B) {
		for range b.N {
			if xDisplay().Width == 0 {
				b.Fatal("no active RandR output")
			}
		}
	})
}
