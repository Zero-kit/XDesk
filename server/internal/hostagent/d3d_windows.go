package hostagent

import (
	"fmt"
	"syscall"
	"unsafe"
)

// All COM calls here use the 64-bit Windows ABI. The vtable indices follow
// dxgi1_2.h, d3d11.h, mfobjects.h, mfidl.h and mftransform.h.
type comScope []*comObj

func (s *comScope) close() {
	for i := len(*s) - 1; i >= 0; i-- {
		(*s)[i].release()
	}
	*s = nil
}
func (s *comScope) keep(p *comObj) *comObj { *s = append(*s, p); return p }
func (s *comScope) query(p *comObj, id *guid) (*comObj, error) {
	v, e := p.queryInterface(id)
	if e != nil {
		return nil, e
	}
	return s.keep(v), nil
}
func checkHR(name string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s HRESULT=0x%08x", name, uint32(hr))
	}
	return nil
}
func (c *comObj) invoke(name string, slot int, args ...any) error {
	return checkHR(name, c.call(slot, args...))
}
func (c *comObj) object(name string, slot int, args ...any) (*comObj, error) {
	var v *comObj
	hr := c.call(slot, append(args, unsafe.Pointer(&v))...)
	if int32(hr) < 0 || v == nil {
		return nil, fmt.Errorf("%s HRESULT=0x%08x", name, uint32(hr))
	}
	return v, nil
}

type adapterDesc struct {
	Name                             [128]uint16
	Vendor, Device, Subsys, Revision uint32
	Video, System, Shared            uintptr
	LUID                             uint64
}
type outputDesc struct {
	Name                     [32]uint16
	Left, Top, Right, Bottom int32
	Attached, Rotation       uint32
	Monitor                  uintptr
}
type desktopGPU struct {
	adapter, output *comObj
	rotation        int
	comScope
	desc                                      adapterDesc
	dev, dc, dup, manager                     *comObj
	video, vc, enum, processor, source, input *comObj
	w, h                                      uint32
	encW, encH                                uint32
	sourceFmt                                 uint32
	serial                                    uint32
}

func (g *desktopGPU) open(fps, kbps int, id uint32) error {
	d, e := findOutput(id, g)
	if e != nil {
		return e
	}
	g.rotation = d.rotation
	adapter, output := g.adapter, g.output
	if e = adapter.invoke("GetAdapterDesc", 8, unsafe.Pointer(&g.desc)); e != nil {
		return e
	}
	hr, _, _ := procD3D11CreateDevice.Call(uintptr(unsafe.Pointer(adapter)), 0, 0, 0x820, 0, 0, 7, uintptr(unsafe.Pointer(&g.dev)), 0, uintptr(unsafe.Pointer(&g.dc)))
	if e = checkHR("D3D11CreateDevice(video)", hr); e != nil {
		return e
	}
	g.keep(g.dev)
	g.keep(g.dc)
	mt, e := g.query(g.dev, &iidMultithread)
	if e != nil {
		mt, e = g.query(g.dc, &iidMultithread)
	}
	if e != nil {
		return e
	}
	mt.call(5, 1) // ID3D10Multithread::SetMultithreadProtected
	o, e := g.query(output, &iidIDXGIOutput1)
	if e != nil {
		return e
	}
	if g.dup, e = o.object("DuplicateOutput", 22, g.dev); e != nil {
		return e
	}
	g.keep(g.dup)
	var desc [9]uint32 // DXGI_OUTDUPL_DESC, including unrotated DXGI_MODE_DESC
	g.dup.call(7, unsafe.Pointer(&desc))
	g.w, g.h = desc[0], desc[1]
	if g.w == 0 || g.h == 0 || g.w%2 != 0 || g.h%2 != 0 {
		return fmt.Errorf("unsupported NV12 dimensions %dx%d", g.w, g.h)
	}
	ew, eh := ScaledEncodeSize(int(g.w), int(g.h), kbps)
	g.encW, g.encH = uint32(ew), uint32(eh)
	var token uint32
	hr, _, _ = procManager.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&g.manager)))
	if e = checkHR("MFCreateDXGIDeviceManager", hr); e != nil {
		return e
	}
	g.keep(g.manager)
	if e = g.manager.invoke("ResetDevice", 7, g.dev, token); e != nil {
		return e
	}
	if g.video, e = g.query(g.dev, &iidVideoDevice); e != nil {
		return e
	}
	if g.vc, e = g.query(g.dc, &iidVideoContext); e != nil {
		return e
	}
	// Progressive input -> scaled output, D3D11_VIDEO_USAGE_OPTIMAL_SPEED.
	spec := [10]uint32{0, uint32(fps), 1, g.w, g.h, uint32(fps), 1, g.encW, g.encH, 1}
	if g.enum, e = g.video.object("CreateVideoProcessorEnumerator", 10, unsafe.Pointer(&spec)); e != nil {
		return e
	}
	g.keep(g.enum)
	if g.processor, e = g.video.object("CreateVideoProcessor", 4, g.enum, 0); e != nil {
		return e
	}
	g.keep(g.processor)
	g.vc.call(37, g.processor, 0, 0) // Disable automatic image enhancement.
	return g.setupSourceFormat(87)
}

func (g *desktopGPU) setupSourceFormat(format uint32) error {
	// Cache only on the GPU. DXGI owns the acquired texture until ReleaseFrame.
	// Note: BindFlags=0x20|0x08 bypasses AMD's E_INVALIDARG (0x80070057) but
	// produces 1 KB solid-black frames in VideoProcessorBlt on AMD Radeon;
	// keep SRV(8) so AMD falls back cleanly to the FFmpeg hardware pipeline.
	tex := d3d11Texture2DDesc{Width: g.w, Height: g.h, MipLevels: 1, ArraySize: 1, Format: format, SampleCount: 1, BindFlags: 8}
	src, e := g.dev.object("CreateTexture2D(desktop)", 5, unsafe.Pointer(&tex), 0)
	if e != nil {
		return e
	}
	g.keep(src)
	iv := [4]uint32{0, 1, 0, 0}
	inp, e := g.video.object("CreateVideoProcessorInputView", 8, src, g.enum, unsafe.Pointer(&iv))
	if e != nil {
		return e
	}
	g.keep(inp)
	g.source = src
	g.input = inp
	g.sourceFmt = format
	// Enable GPU hardware HDR->SDR tone mapping when capturing 16-bit FP16 (scRGB) or 10-bit HDR10 desktops.
	if format == 10 || format == 24 {
		if vc1, err := g.query(g.dc, &iidVideoContext1); err == nil {
			inCS := uint32(10) // DXGI_COLOR_SPACE_RGB_FULL_G10_NONE_P709 (Windows scRGB HDR)
			if format == 24 {
				inCS = 12 // DXGI_COLOR_SPACE_RGB_FULL_G2084_NONE_P2020 (HDR10)
			}
			const outCS = uint32(6) // DXGI_COLOR_SPACE_YCBCR_STUDIO_G22_LEFT_P709 (SDR BT.709)
			vc1.call(72, g.processor, 0, inCS)
			vc1.call(70, g.processor, outCS)
		}
	}
	return nil
}
func (g *desktopGPU) name() string { return syscall.UTF16ToString(g.desc.Name[:]) }

func (g *desktopGPU) acquire(wait int, first bool) (bool, error) {
	var info dxgiOutduplFrameInfo
	var res *comObj
	hr := g.dup.call(8, wait, unsafe.Pointer(&info), unsafe.Pointer(&res))
	if uint32(hr) == 0x887a0027 {
		return false, nil
	}
	if e := checkHR("AcquireNextFrame", hr); e != nil {
		return false, e
	}
	defer g.dup.call(14)
	defer res.release()
	if !first && info.LastPresentTime == 0 {
		return false, nil
	}
	tex, e := res.queryInterface(&iidID3D11Texture2D)
	if e != nil {
		return false, e
	}
	defer tex.release()
	if g.serial == 0 {
		var sd d3d11Texture2DDesc
		tex.call(10, unsafe.Pointer(&sd))
		if sd.Width != g.w || sd.Height != g.h {
			return false, fmt.Errorf("DXGI desktop %dx%d does not match %dx%d", sd.Width, sd.Height, g.w, g.h)
		}
		if sd.Format != g.sourceFmt {
			if sd.Format != 87 && sd.Format != 10 && sd.Format != 24 {
				return false, fmt.Errorf("DXGI desktop fmt=%d unsupported", sd.Format)
			}
			if err := g.setupSourceFormat(sd.Format); err != nil {
				return false, err
			}
		}
	}
	g.dc.call(47, g.source, tex) // CopyResource, no staging texture or CPU mapping.
	return true, nil
}

type processorStream struct {
	Enable, Index, Field, Past, Future                          uint32
	Previous, Input, Next, PreviousRight, InputRight, NextRight *comObj
}

func (g *desktopGPU) convert(sample *comObj) error {
	b, e := sample.object("GetBufferByIndex", 40, 0)
	if e != nil {
		return e
	}
	defer b.release()
	dx, e := b.queryInterface(&iidDXGIBuffer)
	if e != nil {
		return e
	}
	defer dx.release()
	tex, e := dx.object("GetResource", 3, unsafe.Pointer(&iidID3D11Texture2D))
	if e != nil {
		return e
	}
	defer tex.release()
	var index uint32
	if e = dx.invoke("GetSubresourceIndex", 4, unsafe.Pointer(&index)); e != nil {
		return e
	}
	ov := [4]uint32{1, 0, 0, 0}
	var desc d3d11Texture2DDesc
	tex.call(10, unsafe.Pointer(&desc))
	if desc.Format != 103 {
		return fmt.Errorf("allocator returned DXGI format %d, expected NV12", desc.Format)
	}
	if desc.ArraySize > 1 {
		ov = [4]uint32{2, 0, index, 1}
	}
	view, e := g.video.object("CreateVideoProcessorOutputView", 9, tex, g.enum, unsafe.Pointer(&ov))
	if e != nil {
		return e
	}
	defer view.release()
	s := processorStream{Enable: 1, Input: g.input, Field: g.serial}
	g.serial++
	return g.vc.invoke("VideoProcessorBlt", 53, g.processor, view, s.Field, 1, unsafe.Pointer(&s))
}
