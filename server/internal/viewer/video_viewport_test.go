package viewer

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
			x, y, w, h, exact := fitVideoViewport(tc.viewW, tc.viewH, tc.srcW, tc.srcH)
			if got := [4]int{x, y, w, h}; got != tc.want || exact != tc.exact {
				t.Fatalf("viewport=%v exact=%t, want %v exact=%t", got, exact, tc.want, tc.exact)
			}
		})
	}
}
