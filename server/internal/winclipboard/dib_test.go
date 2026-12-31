package winclipboard

import (
	"encoding/binary"
	"image"
	"image/color"
	"testing"
)

func TestClipboardDIBAndPNGRoundTrip(t *testing.T) {
	img := image.NewNRGBA(image.Rect(8, 10, 11, 12))
	img.SetNRGBA(8, 10, color.NRGBA{R: 23, G: 42, B: 68, A: 255})
	img.SetNRGBA(10, 11, color.NRGBA{R: 97, G: 85, B: 1, A: 255})
	dib := PackDIB(img)
	if png := PNGFromDIB(dib, 1); png != nil {
		t.Fatal("encoded PNG exceeded the transfer limit")
	}
	png := PNGFromDIB(dib, 1<<20)
	got := UnpackDIB(DIBFromPNG(png))
	if got == nil || got.Bounds().Size() != img.Bounds().Size() {
		t.Fatalf("clipboard image dimensions changed: %v", got)
	}
	if got.NRGBAAt(0, 0) != img.NRGBAAt(8, 10) || got.NRGBAAt(2, 1) != img.NRGBAAt(10, 11) {
		t.Fatal("clipboard image changed row order or color channels")
	}
}

func TestUnpackBGRXIgnoresReservedBytes(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(i*17 + 1)
	}
	raw := PackDIB(img)
	for _, topDown := range []bool{false, true} {
		if topDown {
			binary.LittleEndian.PutUint32(raw[8:], ^uint32(1)) // height -2
		}
		got := UnpackDIB(raw)
		for y := 0; y < 2; y++ {
			srcY := y
			if topDown {
				srcY = 1 - y
			}
			for x := 0; x < 3; x++ {
				want := img.NRGBAAt(x, srcY)
				want.A = 255
				if got == nil || got.NRGBAAt(x, y) != want {
					t.Fatalf("BGRX mismatch at (%d,%d), topDown=%v", x, y, topDown)
				}
			}
		}
	}
}

func TestUnpackDIBBitfields(t *testing.T) {
	raw := make([]byte, 56)
	put := binary.LittleEndian
	put.PutUint32(raw, 40)
	put.PutUint32(raw[4:], 1)
	put.PutUint32(raw[8:], 1)
	put.PutUint16(raw[12:], 1)
	put.PutUint16(raw[14:], 32)
	put.PutUint32(raw[16:], 3)
	put.PutUint32(raw[40:], 0x000000ff)
	put.PutUint32(raw[44:], 0x0000ff00)
	put.PutUint32(raw[48:], 0x00ff0000)
	copy(raw[52:], []byte{13, 42, 132, 0})
	if img := UnpackDIB(raw); img == nil || img.NRGBAAt(0, 0) != (color.NRGBA{13, 42, 132, 255}) {
		t.Fatal("did not decode the specified RGB masks")
	}
	for _, header := range []uint32{12, 48, 57, 0xffffffff} {
		put.PutUint32(raw, header)
		if UnpackDIB(raw) != nil {
			t.Fatalf("accepted invalid header size %d", header)
		}
	}
	put.PutUint32(raw, 40)
	if UnpackDIB(raw[:51]) != nil || UnpackDIB(raw[:55]) != nil {
		t.Fatal("accepted a truncated mask or pixel")
	}
	put.PutUint32(raw[48:], 0x000000ff)
	if UnpackDIB(raw) != nil {
		t.Fatal("accepted overlapping masks")
	}
}

func TestPackDIBRejectsTooManyPixels(t *testing.T) {
	// A 8192-square bitmap fits the per-axis limits but exceeds the pixel budget.
	// No pixel buffer is needed because rejection must precede pixel reads.
	img := &image.NRGBA{Rect: image.Rect(0, 0, 8192, 8192)}
	if got := PackDIB(img); got != nil {
		t.Fatalf("encoded oversized bitmap into %d bytes", len(got))
	}
}
