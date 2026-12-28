// Package winvideo shares DXGI layouts and format checks between the Windows
// capture and presentation paths. Only the 64-bit ABI is supported.
package winvideo

const (
	FormatP010    = 104
	RGBFullPQ2020 = 12 // DXGI_COLOR_SPACE_RGB_FULL_G2084_NONE_P2020
)

// OutputDesc and OutputDesc1 mirror DXGI_OUTPUT_DESC and DXGI_OUTPUT_DESC1.
type OutputDesc struct {
	Name                     [32]uint16
	Left, Top, Right, Bottom int32
	Attached, Rotation       uint32
	Monitor                  uintptr
}

type OutputDesc1 struct {
	OutputDesc
	BitsPerColor, ColorSpace                          uint32
	Red, Green, Blue, White                           [2]float32
	MinLuminance, MaxLuminance, MaxFullFrameLuminance float32
}

// HDR10Active checks the current desktop mode. The display can advertise
// HDR through EDID even when Windows is presenting SDR.
func (d *OutputDesc1) HDR10Active() bool {
	return d.Attached != 0 && d.BitsPerColor >= 10 && d.ColorSpace == RGBFullPQ2020
}
