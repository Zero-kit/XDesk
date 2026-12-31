package input

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
)

func TestCursorCacheKeyIncludesHotspot(t *testing.T) {
	data := []byte{0xaa, 0xcc}
	base := CursorImageHash(data, 0, 0, 2, 1)
	if len(base) != 16 || base != CursorImageHash(data, 0, 0, 2, 1) {
		t.Fatal("unstable key")
	}
	for _, other := range []string{
		CursorImageHash(data, 1, 0, 2, 1),
		CursorImageHash(data, 0, 1, 2, 1),
		CursorImageHash(data, 0, 0, 1, 2),
		CursorImageHash([]byte{0xaa, 0xcf}, 0, 0, 2, 1),
	} {
		if other == base {
			t.Fatal("distinct cursor images shared a cache key")
		}
	}
}

func TestCursorEncodePNG(t *testing.T) {
	for _, format := range []string{"rgba", "nrgba"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			for _, size := range []int{32, 128, 64, 1, 32} {
				rect := image.Rect(0, 0, size, size)
				var src draw.Image
				if format == "nrgba" {
					src = image.NewNRGBA(rect)
				} else {
					src = image.NewRGBA(rect)
				}
				if size == 1 {
					src.Set(0, 0, color.White)
				} else {
					src.Set(0, 0, color.NRGBA{R: 41, G: 109, B: 54, A: 187})
				}
				var ref bytes.Buffer
				if err := png.Encode(&ref, src); err != nil {
					t.Fatal(err)
				}
				for _, hash := range []string{"", "pixel-hash"} {
					c := CursorImage{W: size, H: size, HotX: size / 2, HotY: size / 3, Hash: hash}
					if err := c.EncodePNG(src); err != nil {
						t.Fatal(err)
					}
					want := hash
					if want == "" {
						want = CursorImageHash(ref.Bytes(), c.HotX, c.HotY, size, size)
					}
					if c.Hash != want || c.PNG != base64.StdEncoding.EncodeToString(ref.Bytes()) {
						t.Fatalf("unexpected cache key or PNG at size %d, original hash %q", size, hash)
					}
				}
			}
		})
	}
}

func TestCursorEncodePNGInvalidSize(t *testing.T) {
	var c CursorImage
	if c.EncodePNG(image.NewRGBA(image.Rectangle{})) == nil || c != (CursorImage{}) {
		t.Fatal("invalid bitmap produced a cursor")
	}
}
