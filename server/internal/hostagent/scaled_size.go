package hostagent

import "math"

// ScaledEncodeSize computes hardware-friendly even dimensions for Dynamic Resolution Scaling (DRS).
// Under constrained bandwidth, downscaling in GPU before encoding avoids macroblock artifacts
// while keeping normalized (0..1) mouse coordinates invariant.
func ScaledEncodeSize(srcW, srcH, bitrateKbps int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return srcW, srcH
	}
	even := func(v int) int {
		v &^= 1
		if v < 2 {
			return 2
		}
		return v
	}
	maxLong := encodeLongLimit(bitrateKbps, false)
	if maxLong == 0 {
		return even(srcW), even(srcH)
	}
	longSide := max(srcW, srcH)
	if longSide <= maxLong {
		return even(srcW), even(srcH)
	}
	scale := float64(maxLong) / float64(longSide)
	encW := even(int(math.Round(float64(srcW) * scale)))
	encH := even(int(math.Round(float64(srcH) * scale)))
	return encW, encH
}
