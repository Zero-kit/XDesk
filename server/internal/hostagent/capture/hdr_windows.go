package capture

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/wincom"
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
	return g.setProcessorColors(rgbFullLinear709, ycbcrStudioPQ2020)
}

func (g *desktopGPU) inputFormat() windows.GUID {
	if g.hdr10 {
		format := mfVideoFormatNV12
		format.Data1 = 0x30313050 // P010
		return format
	}
	return mfVideoFormatNV12
}
