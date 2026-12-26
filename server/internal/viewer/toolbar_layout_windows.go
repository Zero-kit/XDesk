//go:build windows

package viewer

func scaleDPI(px int32, dpi int32) int32 {
	return (px*dpi + 48) / 96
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
