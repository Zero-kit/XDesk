//go:build windows

package viewer

import "xdesk/server/internal/viewer/viewport"

import "testing"

func TestWinPopupBoundsStayWithinMonitor(t *testing.T) {
	work := winRect{-1600, -900, -80, -80}
	for _, dpi := range []int32{96, 120, 144, 192} {
		sc := func(v int32) int32 { return scaleDPI(v, dpi) }
		for _, origin := range [][2]int32{{-1800, -1000}, {-240, -150}, {-1050, -610}} {
			rc := fitWinBounds(origin[0], origin[1], sc(360), sc(150), work, sc(8))
			if rc.Left < work.Left+sc(8) || rc.Top < work.Top+sc(8) || rc.Right > work.Right-sc(8) || rc.Bottom > work.Bottom-sc(8) ||
				rc.Right-rc.Left != sc(360) || rc.Bottom-rc.Top != sc(150) {
				t.Fatalf("confirmation outside work area at %d DPI: %+v", dpi, rc)
			}
		}
		hint, ok := winHintBounds(winRect{-900, -600, 100, 150}, work, dpi)
		if !ok || hint.Left < -900 || hint.Right > work.Right || hint.Bottom != work.Bottom-sc(16) {
			t.Fatalf("hint outside visible video at %d DPI: %+v", dpi, hint)
		}
		if _, ok := winHintBounds(winRect{-160, -500, 200, 500}, work, dpi); ok {
			t.Fatal("hint did not hide when only a sliver of video was visible")
		}
	}
	if got := fitWinBounds(-200, -100, 2000, 1100, work, 0); got != work {
		t.Fatalf("oversized restored window: %+v", got)
	}
}

func TestWinNarrowToolbarKeepsTransportReachable(t *testing.T) {
	for _, dpi := range []int32{96, 120, 144, 192} {
		sc := func(v int32) int32 { return scaleDPI(v, dpi) }
		w, h := winViewerMinimum(winRect{Right: 3840, Bottom: 2160}, dpi)
		if w != sc(920) || h != sc(460) {
			t.Fatalf("unexpected minimum at %d DPI: %d × %d", dpi, w, h)
		}
		w, h = winViewerMinimum(winRect{Right: 800, Bottom: 420}, dpi)
		if w > 800 || h > 420 {
			t.Fatalf("minimum exceeded the work area at %d DPI", dpi)
		}
		for _, room := range []int32{128, 180, 212, 280, 600} {
			name, tabs := winLeftGroupWidths(sc(room), sc(130), true, dpi)
			if name > 0 {
				name += sc(10)
			}
			if tabs < sc(32) || sc(room)-name-tabs-sc(8) < sc(84) || room >= 180 && name == 0 {
				t.Fatalf("lost a control at %d DPI: room=%d, name=%d, tabs=%d", dpi, room, name, tabs)
			}
		}
	}
}

func TestWinStatusPillReservesInfoGlyph(t *testing.T) {
	for _, dpi := range []int32{96, 120, 144, 168, 192, 240} {
		sc := func(v int32) int32 { return scaleDPI(v, dpi) }
		for _, glyph := range []int32{sc(10), sc(14), sc(18)} {
			for _, room := range []int32{sc(84), sc(96), sc(150), sc(360)} {
				bounds := winRect{sc(50), sc(7), sc(50) + room, sc(33)}
				pill, dot, text, info := winStatusPill(bounds, sc(200), glyph, dpi)
				if pill.Right > bounds.Right || dot.Left-pill.Left != sc(8) || pill.Right-info.Right != sc(8) ||
					text.Left-dot.Right != sc(7) || info.Left-text.Right != sc(7) ||
					info.Right-info.Left < glyph+sc(2) || text.Right <= text.Left ||
					(room == sc(360) && text.Right-text.Left != sc(200)) {
					t.Fatalf("status at %d DPI, room=%d, glyph=%d: pill=%v dot=%v text=%v info=%v", dpi, room, glyph, pill, dot, text, info)
				}
			}
		}
	}
}

func TestWinMetricsHeaderReservesMeasuredTitle(t *testing.T) {
	for _, dpi := range []int32{96, 120, 144, 192, 240} {
		sc := func(v int32) int32 { return scaleDPI(v, dpi) }
		for _, codec := range []int32{36, 98, 400} {
			modeW, codecW := winMetricsBadgeWidths(sc(326), sc(88), sc(170), sc(codec), dpi)
			left := sc(326) - sc(12) - codecW - sc(6) - modeW
			if left < sc(88)+sc(8) || modeW < sc(44) || (codec <= 98 && codecW != sc(codec)) {
				t.Fatalf("bad header at %d DPI: mode=%d, codec=%d, left=%d", dpi, modeW, codecW, left)
			}
		}
	}
}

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
				x, y, w, h, exact := viewport.Fit(size[0], size[1]-int(layout.videoTop), 1920, 1080)
				wantX, wantY, wantW, wantH, native := viewport.Fit(size[0], size[1], 1920, 1080)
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
