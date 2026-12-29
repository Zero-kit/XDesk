package winvideo

import "testing"

func TestNV12PlanesUsePaddedLumaPitchForChromaOffset(t *testing.T) {
	const width, height, pitch = 1366, 768, 1408
	lastRow := pitch*height + pitch*(height/2-1)
	raw := make([]byte, lastRow+width)
	raw[pitch*height] = 31
	raw[lastRow+width-1] = 63

	y, uv, ok := NV12Planes(raw, width, height, pitch)
	if !ok || len(y) != pitch*height || uv[0] != 31 || uv[len(uv)-1] != 63 {
		t.Fatalf("incorrect pitched NV12 split: %d %d %t", len(y), len(uv), ok)
	}
	if _, _, ok := NV12Planes(raw[:len(raw)-1], width, height, pitch); ok {
		t.Fatal("short final chroma row was accepted")
	}
	if _, _, ok := NV12Planes(raw, width, height, width-2); ok {
		t.Fatal("stride shorter than the image was accepted")
	}
}
