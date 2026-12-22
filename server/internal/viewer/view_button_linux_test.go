//go:build linux && !android && cgo

package viewer

import (
	"bytes"
	"testing"
)

func TestLinuxViewButtonPixels(t *testing.T) {
	pixels := linuxViewButtonPixels()
	const variants = 4
	size := len(pixels) / variants
	if size == 0 || size%4 != 0 || len(pixels)%variants != 0 {
		t.Fatalf("expected four RGBA textures, got %d bytes", len(pixels))
	}
	for index := 0; index < variants; index++ {
		image := pixels[index*size : (index+1)*size]
		if image[3] != 0 {
			t.Errorf("variant %d paints the top-left corner", index)
		}
		var antialiased bool
		for alpha := 3; alpha < size; alpha += 4 {
			if image[alpha] > 0 && image[alpha] < 255 {
				antialiased = true
				break
			}
		}
		if !antialiased {
			t.Errorf("variant %d has no antialiased edge", index)
		}
		if index > 0 && bytes.Equal(image, pixels[(index-1)*size:index*size]) {
			t.Errorf("variant %d matches the previous state", index)
		}
	}
}
