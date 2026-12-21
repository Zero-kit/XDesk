package viewer

// Snap the dimensions first, then center at integer pixels. Odd padding
// goes to the right/bottom, keeping the source pixel grid aligned.
func fitVideoViewport(viewW, viewH, videoW, videoH int) (x, y, w, h int, exact bool) {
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
