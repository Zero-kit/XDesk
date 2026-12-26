//go:build windows

package viewer

import "testing"

func TestWinFullscreenBarKeepsVideoViewport(t *testing.T) {
	for _, dpi := range []int32{96, 120, 144, 192} {
		height := scaleDPI(40, dpi)
		if windowed := winToolbarLayout(false, false, dpi); windowed.videoTop != height || windowed.barHeight != height {
			t.Fatalf("windowed toolbar at %d DPI: %+v", dpi, windowed)
		}
		for _, revealed := range []bool{false, true} {
			layout := winToolbarLayout(true, revealed, dpi)
			var wantHeight int32
			if revealed {
				wantHeight = height
			}
			if layout.videoTop != 0 || layout.barHeight != wantHeight {
				t.Fatalf("full screen at %d DPI, revealed=%t: %+v", dpi, revealed, layout)
			}
			for _, size := range [][2]int{{1920, 1080}, {2560, 1600}, {3440, 1440}, {1080, 1920}} {
				x, y, w, h, exact := fitVideoViewport(size[0], size[1]-int(layout.videoTop), 1920, 1080)
				wantX, wantY, wantW, wantH, native := fitVideoViewport(size[0], size[1], 1920, 1080)
				if x != wantX || y+int(layout.videoTop) != wantY || w != wantW || h != wantH || exact != native {
					t.Fatalf("toolbar changed %v viewport at %d DPI, revealed=%t", size, dpi, revealed)
				}
			}
		}
	}
}

func TestWinFullscreenBarButtonIsolation(t *testing.T) {
	var held winVideoButtons
	for button := 0; button < 5; button++ {
		if next, forward := held.update(button, false); next != 0 || forward {
			t.Fatalf("toolbar release leaked to video for button %d", button)
		}
	}
	held, _ = held.update(0, true)
	held, _ = held.update(2, true)
	if next, forward := held.update(1, false); next != held || forward {
		t.Fatal("unrelated release interrupted a remote drag")
	}
	held, forward := held.update(0, false)
	if !forward || held == 0 {
		t.Fatal("first release lost capture for a second button")
	}
	if next, forward := held.update(2, false); next != 0 || !forward {
		t.Fatal("last remote release must end capture")
	}
}

func TestWinFullscreenBarMotion(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		dpi, y                     int32
		visible, locked, capturing bool
		show, consume              bool
	}{
		{"top trigger stays local", 96, 4, false, false, false, true, true},
		{"just outside trigger", 96, 5, false, false, false, false, false},
		{"scaled trigger", 144, 6, false, false, false, true, true},
		{"last toolbar pixel", 144, 59, true, false, false, true, true},
		{"first video pixel below toolbar", 144, 60, true, false, false, true, false},
		{"bottom hysteresis", 144, 78, true, false, false, true, false},
		{"hide without swallowing motion", 144, 79, true, false, false, false, false},
		{"FPS lock never reveals", 96, 0, false, true, false, false, false},
		{"FPS lock dismisses", 96, 0, true, true, false, false, false},
		{"drag reaches remote top", 96, 0, false, false, true, false, false},
		{"drag release reaches remote", 96, 0, true, false, true, true, false},
		{"outside client", 96, -1, false, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			show, consume := winFullscreenBarMotion(tc.dpi, tc.y, tc.visible, tc.locked, tc.capturing)
			if show != tc.show || consume != tc.consume {
				t.Errorf("show=%t consume=%t, want %t %t", show, consume, tc.show, tc.consume)
			}
		})
	}
}
