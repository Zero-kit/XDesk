package decoder

import (
	"testing"
	"unsafe"
)

func TestTransformRejectsIncompatibleHDR10BeforeActivation(t *testing.T) {
	for _, cfg := range []TransformConfig{
		{Codec: "H.265", HDR10: true},
		{Codec: "H.265", HDR10: true, Chroma444: true},
		{Codec: "H.264", HDR10: true},
	} {
		if d, err := OpenTransform(cfg); err == nil || d != nil {
			t.Fatalf("accepted %+v without a compatible D3D manager", cfg)
		}
	}
	var d *Transform
	if d.Async() {
		t.Fatal("closed decoder advertised async output")
	}
	d.Close()
}

func TestTransformLayouts(t *testing.T) {
	if unsafe.Sizeof(mftRegisterTypeInfo{}) != 32 || unsafe.Sizeof(mftOutputStreamInfo{}) != 12 {
		t.Fatal("invalid MFT structures")
	}
	if unsafe.Sizeof(uintptr(0)) == 8 && unsafe.Sizeof(mftOutputDataBuffer{}) != 32 {
		t.Fatal("invalid 64-bit output buffer layout")
	}
	for codec, subtype := range map[string]uint32{"H.264": 0x34363248, "H.265": 0x43564548, "AV1": 0x31305641} {
		if mfVideoSubtype(codec).Data1 != subtype {
			t.Fatalf("wrong subtype for %s", codec)
		}
	}
}
