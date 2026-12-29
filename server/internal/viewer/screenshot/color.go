//go:build !android

package screenshot

import (
	"encoding/binary"
	"image"
	"math"
)

// SDRImage converts an owned, tightly packed BGRA8 or RGB10A2 buffer in place.
// Invalid dimensions return nil.
// Convert HDR10 PQ/BT.2020 into a displayable SDR screenshot. This conversion
// and PNG encoding run outside the render loop.
func SDRImage(pixels []byte, width, height int, hdr bool) *image.NRGBA {
	if width <= 0 || height <= 0 || len(pixels)%4 != 0 || len(pixels)/4/width != height || len(pixels)/4%width != 0 {
		return nil
	}
	img := &image.NRGBA{Pix: pixels, Stride: width * 4, Rect: image.Rect(0, 0, width, height)}
	if !hdr {
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+2] = img.Pix[i+2], img.Pix[i]
			img.Pix[i+3] = 255
		}
		return img
	}
	var pq [1024]float64
	for i := range pq {
		const m1, m2 = 2610.0 / 16384, 2523.0 / 32
		const c1, c2, c3 = 3424.0 / 4096, 2413.0 / 128, 2392.0 / 128
		p := math.Pow(float64(i)/1023, 1/m2)
		pq[i] = math.Pow(max(0, (p-c1)/(c2-c3*p)), 1/m1) * (10000.0 / 203)
	}
	for i := 0; i < len(img.Pix); i += 4 {
		pixel := binary.LittleEndian.Uint32(img.Pix[i:])
		r, g, b := pq[pixel&1023], pq[pixel>>10&1023], pq[pixel>>20&1023]
		red := max(0, 1.6605*r-0.5876*g-0.0728*b)
		green := max(0, -0.1246*r+1.1329*g-0.0083*b)
		blue := max(0, -0.0182*r-0.1006*g+1.1187*b)
		peak := max(red, green, blue)
		if peak > 0.75 {
			scale := (1 - 0.0625/(peak-0.5)) / peak // Smooth highlight roll-off above SDR white.
			red, green, blue = red*scale, green*scale, blue*scale
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = srgb(red), srgb(green), srgb(blue), 255
	}
	return img
}

func srgb(v float64) byte {
	if v > 0.0031308 {
		v = 1.055*math.Pow(v, 1.0/2.4) - 0.055
	} else {
		v *= 12.92
	}
	return byte(math.Round(min(1, max(0, v)) * 255))
}
