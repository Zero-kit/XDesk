// Package viewport maps video pixels and absolute cursor positions to native windows.
package viewport

import "math"

func ValidCursorPosition(x, y int) bool {
	return x >= 0 && y >= 0 && x <= 65535 && y <= 65535
}

// Cursor coordinates address the first and last pixels of the displayed
// desktop. Keep the right and bottom edges inside the video, even at 65535.
func CursorPoint(x, y, w, h int) (int, int, bool) {
	if !ValidCursorPosition(x, y) || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return int(math.Round(float64(x) * float64(w-1) / 65535)),
		int(math.Round(float64(y) * float64(h-1) / 65535)), true
}

// Snap the dimensions first, then center at integer pixels. Odd padding
// goes to the right/bottom, keeping the source pixel grid aligned.
func Fit(viewW, viewH, videoW, videoH int) (x, y, w, h int, exact bool) {
	w, h = viewW, viewH
	if min(viewW, viewH, videoW, videoH) <= 0 {
		return
	}
	if int64(viewW)*int64(videoH) > int64(viewH)*int64(videoW) {
		w = max(1, int((int64(viewH)*int64(videoW)+int64(videoH)/2)/int64(videoH)))
	} else {
		h = max(1, int((int64(viewW)*int64(videoH)+int64(videoW)/2)/int64(videoW)))
	}
	return (viewW - w) / 2, (viewH - h) / 2, w, h, w == videoW && h == videoH
}
