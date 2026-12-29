package hostagent

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/hostagent/wincom"
	"xdesk/server/internal/winvideo"
)

// DXGI_FORMAT (dxgiformat.h) and DXGI_COLOR_SPACE_TYPE (dxgicommon.h).
const (
	dxgiRGBA16F       = 10
	dxgiP010          = winvideo.FormatP010
	rgbFullLinear709  = 1
	ycbcrStudioPQ2020 = 13
)

// IDXGIOutput6::GetDesc1 describes the *current* active colour space, as
// opposed to EDID capabilities, which remain HDR-capable while HDR is off.
func (g *desktopGPU) duplicateFP16() (*wincom.Object, error) {
	iid := windows.GUID{Data1: 0x068346e8, Data2: 0xaaec, Data3: 0x4b84, Data4: [8]byte{0xad, 0xd7, 0x13, 0x7f, 0x51, 0x3f, 0x77, 0xa1}}
	output6, err := g.query(g.output, &iid)
	if err != nil {
		return nil, err
	}
	var d winvideo.OutputDesc1
	if err := output6.Invoke("IDXGIOutput6::GetDesc1", 27, unsafe.Pointer(&d)); err != nil {
		return nil, err
	}
	if !d.HDR10Active() {
		return nil, fmt.Errorf("HDR inactive on display")
	}
	// DuplicateOutput1 (inherited from IDXGIOutput5) may still return
	// BGRA8. acquire validates the actual texture before the first copy.
	format := uint32(dxgiRGBA16F)
	return output6.GetObject("DuplicateOutput1", 26, g.dev, 0, 1, unsafe.Pointer(&format))
}

func (g *desktopGPU) configureHDR10() error {
	// Require conversion support for this exact input/output pair, not
	// separate lists of supported pixel formats. No CPU map on the frame path.
	enumIID := windows.GUID{Data1: 0x465217f2, Data2: 0x5568, Data3: 0x43cf, Data4: [8]byte{0xb5, 0xb9, 0xf6, 0x1d, 0x54, 0x53, 0x1c, 0xa1}}
	enum1, err := g.query(g.enum, &enumIID)
	if err != nil {
		return err
	}
	var supported uint32
	if err = enum1.Invoke("CheckVideoProcessorFormatConversion", 13, dxgiRGBA16F, rgbFullLinear709, dxgiP010, ycbcrStudioPQ2020, unsafe.Pointer(&supported)); err != nil {
		return err
	}
	if supported == 0 {
		return fmt.Errorf("GPU cannot convert scRGB to PQ P010")
	}
	vcIID := windows.GUID{Data1: 0xa7f026da, Data2: 0xa5f8, Data3: 0x4487, Data4: [8]byte{0xa5, 0x64, 0x15, 0xe3, 0x43, 0x57, 0x65, 0x1e}}
	vc1, err := g.query(g.dc, &vcIID)
	if err != nil {
		return err
	}
	// ID3D11VideoContext1 (d3d11_1.h). Both setters return void.
	vc1.Call(74, g.processor, 0, rgbFullLinear709)
	vc1.Call(70, g.processor, ycbcrStudioPQ2020)
	var in, out uint32
	vc1.Call(76, g.processor, 0, unsafe.Pointer(&in))
	vc1.Call(72, g.processor, unsafe.Pointer(&out))
	if in != rgbFullLinear709 || out != ycbcrStudioPQ2020 {
		return fmt.Errorf("GPU rejected HDR color spaces: %d -> %d", in, out)
	}
	return nil
}

func (g *desktopGPU) inputFormat() windows.GUID {
	if g.hdr10 {
		format := mfVideoFormatNV12
		format.Data1 = 0x30313050 // P010
		return format
	}
	return mfVideoFormatNV12
}

// IMFAttributes values are SDK enums, not H.265 VUI code points. Require
// both the P010 input and Main10 compressed type to accept the same values.
func describeHDR10(mt *wincom.Object) error {
	for _, a := range []struct {
		id    windows.GUID
		value uint32
	}{
		{windows.GUID{Data1: 0x5fb0fce9, Data2: 0xbe5c, Data3: 0x4935, Data4: [8]byte{0xa8, 0x11, 0xec, 0x83, 0x8f, 0x8e, 0xed, 0x93}}, 15}, // MFVideoTransFunc_2084
		{windows.GUID{Data1: 0xdbfbe4d7, Data2: 0x0740, Data3: 0x4ee0, Data4: [8]byte{0x81, 0x92, 0x85, 0x0a, 0xb0, 0xe2, 0x19, 0x35}}, 9},  // MFVideoPrimaries_BT2020
		{windows.GUID{Data1: 0x3e23d450, Data2: 0x2c75, Data3: 0x4d25, Data4: [8]byte{0xa0, 0x0e, 0xb9, 0x16, 0x70, 0xd1, 0x23, 0x27}}, 4},  // MFVideoTransferMatrix_BT2020_10
		{windows.GUID{Data1: 0xc21b8ee5, Data2: 0xb956, Data3: 0x4071, Data4: [8]byte{0x8d, 0xaf, 0x32, 0x5e, 0xdf, 0x5c, 0xab, 0x11}}, 2},  // MFNominalRange_16_235
	} {
		if err := mt.Invoke("IMFMediaType HDR color", 21, unsafe.Pointer(&a.id), a.value); err != nil {
			return err
		}
	}
	return nil
}
