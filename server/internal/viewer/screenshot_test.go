//go:build !android

package viewer

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestScreenshotPNGPreservesSavedImageOnClipboardFailure(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	img.SetNRGBA(1, 0, color.NRGBA{R: 17, G: 25, B: 80, A: 255})
	for _, copied := range []bool{true, false} {
		dir := t.TempDir()
		var clip []byte
		name, err := saveScreenshotPNG(dir, img, func(data []byte) bool {
			clip = data
			return copied
		})
		if (err == nil) != copied || name == "" {
			t.Fatalf("copied=%v: name=%q, err=%v", copied, name, err)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(clip, data) {
			t.Fatalf("clipboard and saved file differ: %v", err)
		}
		got, err := png.Decode(bytes.NewReader(data))
		if err != nil || got.Bounds() != img.Bounds() || color.NRGBAModel.Convert(got.At(1, 0)) != img.NRGBAAt(1, 0) {
			t.Fatalf("bad screenshot: %v", err)
		}
	}
	if name, err := saveScreenshotPNG(filepath.Join(t.TempDir(), "missing"), img, nil); err == nil || name != "" {
		t.Fatal("failed write was reported as a saved screenshot")
	}
}
