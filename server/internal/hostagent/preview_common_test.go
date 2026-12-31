package hostagent

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"
)

func TestEncodeScaledJPEG(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		width, height, limit, wantW, wantH int
	}{
		{"defaults", 1920, 1080, 0, 480, 270},
		{"portrait", 1200, 1920, 480, 480, 768},
		{"odd", 97, 53, 27, 27, 14},
		{"no upscale", 33, 21, 40, 33, 21},
		{"single row", 99, 1, 8, 8, 1},
		{"empty", 0, 10, 8, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := image.NewYCbCr(image.Rect(3, 5, tc.width+3, tc.height+5), image.YCbCrSubsampleRatio420)
			data, err := encodeScaledJPEG(src, tc.limit, 0)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantW == 0 {
				if len(data) != 0 {
					t.Fatal("expected empty preview")
				}
				return
			}
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.Width != tc.wantW || cfg.Height != tc.wantH {
				t.Fatalf("got %dx%d, err %v, want %dx%d", cfg.Width, cfg.Height, err, tc.wantW, tc.wantH)
			}
		})
	}
}

// A 2x reduction of alternating black and white lines should yield gray,
// regardless of which column starts the pattern.
func TestPreviewThinLines(t *testing.T) {
	src := image.NewYCbCr(image.Rect(3, 5, 67, 37), image.YCbCrSubsampleRatio420)
	for i := range src.Y {
		src.Y[i] = byte(i%2) * 255
	}
	for i := range src.Cb {
		src.Cb[i], src.Cr[i] = 128, 128
	}
	data, err := encodeScaledJPEG(src, 32, 65)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := img.At(16, 8).RGBA()
	for _, v := range []uint32{r, g, b} {
		if v>>8 < 120 || v>>8 > 136 {
			t.Fatalf("aliased stripe, got RGB %d %d %d", r>>8, g>>8, b>>8)
		}
	}
}
