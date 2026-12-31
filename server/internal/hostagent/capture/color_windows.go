package capture

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/wincom"
)

func (g *desktopGPU) configureSDR() error {
	// DXGI_COLOR_SPACE_RGB_FULL_G22_NONE_P709 -> YCBCR_STUDIO_G22_LEFT_P709.
	// The default processor range varies by driver. An untagged video stream
	// is normally decoded as studio range, crushing both ends of full-range Y.
	const rgbFull709, ycbcrStudio709 = 0, 8
	if err := g.setProcessorColors(rgbFull709, ycbcrStudio709); err == nil {
		return nil
	}
	// Older ID3D11VideoContext: YCbCr_Matrix (bit 2) and Nominal_Range
	// (bits 4..5) use D3D11 enums, not the Media Foundation range values.
	input, output := uint32(2<<4|1<<2), uint32(1<<4|1<<2)
	g.vc.Call(28, g.processor, 0, unsafe.Pointer(&input))
	g.vc.Call(15, g.processor, unsafe.Pointer(&output))
	var in, out uint32
	g.vc.Call(41, g.processor, 0, unsafe.Pointer(&in))
	g.vc.Call(22, g.processor, unsafe.Pointer(&out))
	// Only RGB_Range matters for BGRA; YCbCr_Matrix and Nominal_Range
	// describe the NV12 output.
	if in&(1<<1) != 0 || out&0x34 != output {
		return fmt.Errorf("GPU rejected SDR color spaces: %#x -> %#x", in, out)
	}
	return nil
}

func (g *desktopGPU) setProcessorColors(input, output uint32) error {
	vcIID := windows.GUID{Data1: 0xa7f026da, Data2: 0xa5f8, Data3: 0x4487, Data4: [8]byte{0xa5, 0x64, 0x15, 0xe3, 0x43, 0x57, 0x65, 0x1e}}
	vc1, err := g.query(g.dc, &vcIID)
	if err != nil {
		return err
	}
	// ID3D11VideoContext1 (d3d11_1.h). Both setters return void.
	vc1.Call(74, g.processor, 0, input)
	vc1.Call(70, g.processor, output)
	var in, out uint32
	vc1.Call(76, g.processor, 0, unsafe.Pointer(&in))
	vc1.Call(72, g.processor, unsafe.Pointer(&out))
	if in != input || out != output {
		return fmt.Errorf("GPU rejected video color spaces: %d -> %d", in, out)
	}
	return nil
}

// IMFAttributes values are SDK enums, not H.265 VUI code points.
// Apply the same metadata to the input surface and compressed output.
func describeVideoColor(mt *wincom.Object, hdr10 bool) error {
	// SDR desktops carry sRGB values in limited-range BT.709 NV12.
	transfer, primaries, matrix := uint32(7), uint32(2), uint32(1)
	if hdr10 {
		transfer, primaries, matrix = 15, 9, 4 // PQ, BT.2020, BT.2020 10-bit
	}
	for _, a := range []struct {
		id    windows.GUID
		value uint32
	}{
		{windows.GUID{Data1: 0x5fb0fce9, Data2: 0xbe5c, Data3: 0x4935, Data4: [8]byte{0xa8, 0x11, 0xec, 0x83, 0x8f, 0x8e, 0xed, 0x93}}, transfer},  // MF_MT_TRANSFER_FUNCTION
		{windows.GUID{Data1: 0xdbfbe4d7, Data2: 0x0740, Data3: 0x4ee0, Data4: [8]byte{0x81, 0x92, 0x85, 0x0a, 0xb0, 0xe2, 0x19, 0x35}}, primaries}, // MF_MT_VIDEO_PRIMARIES
		{windows.GUID{Data1: 0x3e23d450, Data2: 0x2c75, Data3: 0x4d25, Data4: [8]byte{0xa0, 0x0e, 0xb9, 0x16, 0x70, 0xd1, 0x23, 0x27}}, matrix},    // MF_MT_YUV_MATRIX
		{windows.GUID{Data1: 0xc21b8ee5, Data2: 0xb956, Data3: 0x4071, Data4: [8]byte{0x8d, 0xaf, 0x32, 0x5e, 0xdf, 0x5c, 0xab, 0x11}}, 2},         // MFNominalRange_16_235
	} {
		if err := mt.Invoke("IMFMediaType video color", 21, unsafe.Pointer(&a.id), a.value); err != nil {
			return err
		}
	}
	return nil
}
