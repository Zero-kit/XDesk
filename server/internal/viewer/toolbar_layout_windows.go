//go:build windows

package viewer

type winRect struct {
	Left, Top, Right, Bottom int32
}

func scaleDPI(px int32, dpi int32) int32 {
	return (px*dpi + 48) / 96
}

func winViewerMinimum(work winRect, dpi int32) (int32, int32) {
	return min(scaleDPI(920, dpi), work.Right-work.Left), min(scaleDPI(460, dpi), work.Bottom-work.Top)
}

func winFPSAvailable(rate, maxFPS int) bool {
	return rate <= 60 || maxFPS <= 0 || rate <= maxFPS+5
}

// Keep transport selection reachable with a long device name or many tabs.
// Display selection can collapse into a single 32 DIP dropdown.
func winLeftGroupWidths(available, nameWidth int32, displays bool, dpi int32) (name, display int32) {
	room := available - scaleDPI(84, dpi)
	if displays {
		room -= scaleDPI(8, dpi)
		nameWidth = min(nameWidth, room-scaleDPI(32, dpi)-scaleDPI(10, dpi))
	}
	name = min(nameWidth, room-scaleDPI(10, dpi))
	if name < scaleDPI(40, dpi) {
		name = 0
	} else {
		room -= name + scaleDPI(10, dpi)
	}
	if displays {
		display = max(0, room)
	}
	return name, display
}

// Reserve the measured info glyph (including room for font overhang) before
// fitting the summary. Only the text can shrink when display tabs take space.
func winStatusPill(bounds winRect, textWidth, glyphWidth, dpi int32) (pill, dot, text, info winRect) {
	pad, gap, size := scaleDPI(8, dpi), scaleDPI(7, dpi), scaleDPI(7, dpi)
	icon := max(scaleDPI(14, dpi), glyphWidth+scaleDPI(2, dpi))
	fixed := 2*(pad+gap) + size + icon
	pill = bounds
	pill.Right = min(bounds.Right, bounds.Left+max(scaleDPI(96, dpi), fixed+textWidth))
	y := pill.Top + (pill.Bottom-pill.Top-size)/2
	dot = winRect{pill.Left + pad, y, pill.Left + pad + size, y + size}
	info = winRect{pill.Right - pad - icon, pill.Top, pill.Right - pad, pill.Bottom}
	text = winRect{dot.Right + gap, pill.Top, info.Left - gap, pill.Bottom}
	return
}

// All inputs are physical pixels on the virtual desktop, including negative
// monitor origins. Clamp the size before positioning either edge.
func fitWinBounds(x, y, w, h int32, work winRect, margin int32) winRect {
	margin = max(0, min(margin, (work.Right-work.Left-1)/2, (work.Bottom-work.Top-1)/2))
	w = max(1, min(w, work.Right-work.Left-2*margin))
	h = max(1, min(h, work.Bottom-work.Top-2*margin))
	x = max(work.Left+margin, min(x, work.Right-margin-w))
	y = max(work.Top+margin, min(y, work.Bottom-margin-h))
	return winRect{x, y, x + w, y + h}
}

func winHintBounds(video, monitor winRect, dpi int32) (winRect, bool) {
	left, right := max(video.Left, monitor.Left), min(video.Right, monitor.Right)
	top, bottom := max(video.Top, monitor.Top), min(video.Bottom, monitor.Bottom)
	w := min(scaleDPI(475, dpi), right-left-scaleDPI(24, dpi))
	h := scaleDPI(40, dpi)
	if w < scaleDPI(220, dpi) || bottom-top < h*2 {
		return winRect{}, false
	}
	x, y := left+(right-left-w)/2, bottom-h-scaleDPI(16, dpi)
	return winRect{x, y, x + w, y + h}, true
}

func winMetricsBadgeWidths(width, titleRight, modeWidth, codecWidth, dpi int32) (mode, codec int32) {
	available := max(0, width-scaleDPI(12, dpi)-titleRight-scaleDPI(8, dpi)-scaleDPI(6, dpi))
	codec = min(max(0, available-scaleDPI(44, dpi)), max(scaleDPI(36, dpi), codecWidth))
	mode = min(scaleDPI(110, dpi), available-codec, max(scaleDPI(44, dpi), modeWidth))
	return mode, codec
}

type winBarLayout struct {
	videoTop, barHeight int32
}

// In full screen only the overlay changes height. The video and its input
// coordinates always start at the top of the client area.
func winToolbarLayout(fullscreen, revealed bool, dpi int32) winBarLayout {
	height := scaleDPI(40, dpi)
	if !fullscreen {
		return winBarLayout{videoTop: height, barHeight: height}
	}
	if revealed {
		return winBarLayout{barHeight: height}
	}
	return winBarLayout{}
}

// A captured drag must be able to reach the top row of the remote desktop.
// Keep a small exit margin below the bar so it doesn't flicker at the edge.
func winFullscreenBarMotion(dpi, y int32, visible, locked, capturing bool) (show, consume bool) {
	if locked || capturing || y < 0 {
		return visible && !locked, false
	}
	if !visible {
		show = y <= scaleDPI(4, dpi)
		return show, show
	}
	height := winToolbarLayout(true, true, dpi).barHeight
	return y <= height+scaleDPI(12, dpi), y < height
}

// A toolbar command can dismiss the popup on button-down. Forward a release
// over the video only if that button was originally pressed on the video.
type winVideoButtons uint8

func (held winVideoButtons) update(button int, down bool) (winVideoButtons, bool) {
	mask := winVideoButtons(1 << button)
	if down {
		return held | mask, true
	}
	return held &^ mask, held&mask != 0
}
