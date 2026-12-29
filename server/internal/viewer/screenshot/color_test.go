//go:build !android

package screenshot

import (
	"bytes"
	"testing"
)

func TestSDRImageChannelsAndPQEndpoints(t *testing.T) {
	bgra := []byte{12, 34, 56, 78}
	img := SDRImage(bgra, 1, 1, false)
	if img == nil || !bytes.Equal(img.Pix, []byte{56, 34, 12, 255}) || &img.Pix[0] != &bgra[0] {
		t.Fatal("invalid in-place BGRA conversion")
	}
	hdr := []byte{0, 0, 0, 0, 255, 255, 255, 255}
	img = SDRImage(hdr, 2, 1, true)
	if img == nil || !bytes.Equal(img.Pix, []byte{0, 0, 0, 255, 255, 255, 255, 255}) {
		t.Fatal("HDR black and white endpoints changed", hdr)
	}
	if SDRImage(hdr[:7], 2, 1, true) != nil || SDRImage(hdr, 0, 1, true) != nil || SDRImage(hdr, 1, 1, false) != nil {
		t.Fatal("accepted incorrect dimensions")
	}
}
