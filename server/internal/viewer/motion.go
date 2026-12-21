package viewer

import "time"

func easedProgress(elapsed time.Duration, ms int) float64 {
	if elapsed <= 0 {
		return 0
	}
	if elapsed >= time.Duration(ms)*time.Millisecond {
		return 1
	}
	x := float64(elapsed) * float64(len(motionEase)-1) / float64(time.Duration(ms)*time.Millisecond)
	i := int(x)
	return motionEase[i] + (motionEase[i+1]-motionEase[i])*(x-float64(i))
}

// Interpolate COLORREF channels separately to avoid carry between channels.
func mixRGB(from, to uintptr, progress float64) uintptr {
	var result uintptr
	for shift := 0; shift < 24; shift += 8 {
		a, b := float64((from>>shift)&255), float64((to>>shift)&255)
		result |= uintptr(a+(b-a)*progress+0.5) << shift
	}
	return result
}

type colorTransition struct {
	start    time.Time
	from, to uintptr
}

func (c colorTransition) at(now time.Time) uintptr {
	return mixRGB(c.from, c.to, easedProgress(now.Sub(c.start), motionControlMS))
}
