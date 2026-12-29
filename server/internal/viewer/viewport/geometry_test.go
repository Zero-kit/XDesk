package viewport

import "testing"

func TestFitVideoViewportSnapsToPixels(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		viewW, viewH, srcW, srcH int
		want                     [4]int
		exact                    bool
	}{
		{"pixel aligned", 1920, 1080, 1920, 1080, [4]int{0, 0, 1920, 1080}, true},
		{"odd letterbox", 1921, 1080, 1920, 1080, [4]int{0, 0, 1920, 1080}, true},
		{"maximized below toolbar", 1920, 1040, 1920, 1080, [4]int{35, 0, 1849, 1040}, false},
		{"portrait source", 1920, 1080, 1080, 1920, [4]int{656, 0, 608, 1080}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, y, w, h, exact := Fit(tc.viewW, tc.viewH, tc.srcW, tc.srcH)
			if got := [4]int{x, y, w, h}; got != tc.want || exact != tc.exact {
				t.Fatalf("viewport=%v exact=%t, want %v exact=%t", got, exact, tc.want, tc.exact)
			}
		})
	}
}

func TestCursorPointUsesDisplayedPixels(t *testing.T) {
	for _, tc := range []struct {
		x, y, w, h   int
		wantX, wantY int
		valid        bool
	}{
		{0, 0, 1920, 1080, 0, 0, true},
		{65535, 65535, 1920, 1080, 1919, 1079, true},
		{32768, 32768, 960, 540, 480, 270, true},
		{65535, 0, 1, 1, 0, 0, true},
		{-1, -1, 1920, 1080, 0, 0, false},
		{0, 65536, 1920, 1080, 0, 0, false},
		{0, 0, 0, 1080, 0, 0, false},
	} {
		x, y, ok := CursorPoint(tc.x, tc.y, tc.w, tc.h)
		if ok != tc.valid || x != tc.wantX || y != tc.wantY {
			t.Fatalf("%+v produced (%d,%d) ok=%t", tc, x, y, ok)
		}
	}
	// Portrait stream on a landscape monitor to the left of the primary,
	// below a local toolbar. Rightmost pixel must stay inside the video.
	vx, vy, w, h, _ := Fit(1920, 1080, 1080, 1920)
	dx, dy, ok := CursorPoint(65535, 0, w, h)
	if !ok || -1920+vx+dx != -657 || 40+vy+dy != 40 {
		t.Fatalf("wrong local cursor position: %d,%d", vx+dx, vy+dy)
	}
}
