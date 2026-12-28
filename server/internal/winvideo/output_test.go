package winvideo

import (
	"testing"
	"unsafe"
)

func TestDXGIOutputLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit DXGI only")
	}
	var d OutputDesc1
	if unsafe.Sizeof(d) != 152 || unsafe.Sizeof(d.OutputDesc) != 96 || unsafe.Offsetof(d.OutputDesc.Monitor) != 88 ||
		unsafe.Offsetof(d.BitsPerColor) != 96 || unsafe.Offsetof(d.ColorSpace) != 100 {
		t.Fatal("DXGI_OUTPUT_DESC1 layout mismatch")
	}
}

func TestActiveHDR10Output(t *testing.T) {
	for _, tc := range []struct {
		attached, bits, space uint32
		want                  bool
	}{
		{1, 10, 12, true}, {1, 12, 12, true},
		{1, 8, 12, false}, {1, 10, 0, false}, {1, 10, 1, false}, {0, 10, 12, false},
	} {
		d := OutputDesc1{OutputDesc: OutputDesc{Attached: tc.attached}, BitsPerColor: tc.bits, ColorSpace: tc.space}
		if d.HDR10Active() != tc.want {
			t.Errorf("unexpected HDR10 state: %+v", tc)
		}
	}
}
