package capture

import (
	"context"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/hostagent/encode"
	"xdesk/server/internal/wincom"
	"xdesk/server/internal/winvideo"
)

// All COM calls here use the 64-bit Windows ABI. The vtable indices follow
// dxgi1_2.h, d3d11.h, mfobjects.h, mfidl.h and mftransform.h.
type comScope []*wincom.Object

func (s *comScope) close() {
	for i := len(*s) - 1; i >= 0; i-- {
		(*s)[i].Release()
	}
	*s = nil
}
func (s *comScope) keep(p *wincom.Object) *wincom.Object { *s = append(*s, p); return p }
func (s *comScope) query(p *wincom.Object, id *windows.GUID) (*wincom.Object, error) {
	v, e := p.QueryInterface(id)
	if e != nil {
		return nil, e
	}
	return s.keep(v), nil
}

type adapterDesc struct {
	Name                             [128]uint16
	Vendor, Device, Subsys, Revision uint32
	Video, System, Shared            uintptr
	LUID                             uint64
}
type outputDesc = winvideo.OutputDesc
type desktopGPU struct {
	resize          *encode.ResizePlan
	adapter, output *wincom.Object
	rotation        int
	comScope
	desc                                      adapterDesc
	dev, dc, dup, manager                     *wincom.Object
	video, vc, enum, processor, source, input *wincom.Object
	w, h                                      uint32
	encW, encH                                uint32
	sourceFmt                                 uint32
	hdr10                                     bool
	serial                                    uint32
}

func (g *desktopGPU) open(ctx context.Context, fps, kbps int, id uint32) error {
	d, e := findOutput(ctx, id, g)
	if e != nil {
		return e
	}
	g.rotation = d.rotation
	adapter, output := g.adapter, g.output
	if e = adapter.Invoke("GetAdapterDesc", 8, unsafe.Pointer(&g.desc)); e != nil {
		return e
	}
	hr, _, _ := procD3D11CreateDevice.Call(uintptr(unsafe.Pointer(adapter)), 0, 0, 0x820, 0, 0, 7, uintptr(unsafe.Pointer(&g.dev)), 0, uintptr(unsafe.Pointer(&g.dc)))
	if e = wincom.CheckHR("D3D11CreateDevice(video)", hr); e != nil {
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
	mt.Call(5, 1) // ID3D10Multithread::SetMultithreadProtected
	if g.hdr10 {
		if d.IsVirtual {
			return fmt.Errorf("HDR inactive on display %d", d.ID)
		}
		g.dup, e = g.duplicateFP16()
	} else {
		o, err := g.query(output, &iidIDXGIOutput1)
		if err != nil {
			return err
		}
		g.dup, e = o.GetObject("DuplicateOutput", 22, g.dev)
	}
	if e != nil {
		return e
	}
	g.keep(g.dup)
	var desc [9]uint32 // DXGI_OUTDUPL_DESC, including desktop DXGI_MODE_DESC
	g.dup.Call(7, unsafe.Pointer(&desc))
	g.w, g.h = desc[0], desc[1]
	// AcquireNextFrame returns the unrotated surface, even when ModeDesc
	// reports the rotated desktop dimensions. Keep rotation metadata for the viewer.
	switch desc[7] { // DXGI_MODE_ROTATION
	case 2, 4: // DXGI_MODE_ROTATION_ROTATE90 / ROTATE270
		g.w, g.h = g.h, g.w
	}
	if g.w == 0 || g.h == 0 || g.w%2 != 0 || g.h%2 != 0 {
		return fmt.Errorf("unsupported 4:2:0 dimensions %dx%d", g.w, g.h)
	}
	ew, eh := encode.ScaledSize(int(g.w), int(g.h), kbps)
	g.encW, g.encH = uint32(ew), uint32(eh)
	var token uint32
	hr, _, _ = procManager.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&g.manager)))
	if e = wincom.CheckHR("MFCreateDXGIDeviceManager", hr); e != nil {
		return e
	}
	g.keep(g.manager)
	if e = g.manager.Invoke("ResetDevice", 7, g.dev, token); e != nil {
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
	if g.enum, e = g.video.GetObject("CreateVideoProcessorEnumerator", 10, unsafe.Pointer(&spec)); e != nil {
		return e
	}
	g.keep(g.enum)
	if g.processor, e = g.video.GetObject("CreateVideoProcessor", 4, g.enum, 0); e != nil {
		return e
	}
	g.keep(g.processor)
	g.vc.Call(37, g.processor, 0, 0) // Disable automatic image enhancement.
	if g.hdr10 {
		if e := g.configureHDR10(); e != nil {
			return e
		}
		return g.setupSourceFormat(dxgiRGBA16F)
	}
	if err := g.configureSDR(); err != nil {
		return err
	}
	return g.setupSourceFormat(87)
}

func (g *desktopGPU) setupSourceFormat(format uint32) error {
	// Only CopyResource and the video processor use this GPU texture. An
	// unbound default-usage texture is valid for a processor input view.
	tex := d3d11Texture2DDesc{Width: g.w, Height: g.h, MipLevels: 1, ArraySize: 1, Format: format, SampleCount: 1}
	src, e := g.dev.GetObject("CreateTexture2D(desktop)", 5, unsafe.Pointer(&tex), 0)
	if e != nil {
		return e
	}
	g.keep(src)
	iv := [4]uint32{0, 1, 0, 0}
	inp, e := g.video.GetObject("CreateVideoProcessorInputView", 8, src, g.enum, unsafe.Pointer(&iv))
	if e != nil {
		return e
	}
	g.keep(inp)
	g.source = src
	g.input = inp
	g.sourceFmt = format
	return nil
}
func (g *desktopGPU) name() string { return syscall.UTF16ToString(g.desc.Name[:]) }

func (g *desktopGPU) acquire(wait int, first bool) (bool, error) {
	var info dxgiOutduplFrameInfo
	var res *wincom.Object
	hr := g.dup.Call(8, wait, unsafe.Pointer(&info), unsafe.Pointer(&res))
	if uint32(hr) == 0x887a0027 {
		return false, nil
	}
	if e := wincom.CheckHR("AcquireNextFrame", hr); e != nil {
		return false, e
	}
	defer g.dup.Call(14)
	defer res.Release()
	if !first && info.LastPresentTime == 0 {
		return false, nil
	}
	tex, e := res.QueryInterface(&iidID3D11Texture2D)
	if e != nil {
		return false, e
	}
	defer tex.Release()
	if g.serial == 0 {
		var sd d3d11Texture2DDesc
		tex.Call(10, unsafe.Pointer(&sd))
		if sd.Width != g.w || sd.Height != g.h {
			return false, fmt.Errorf("DXGI desktop %dx%d does not match %dx%d", sd.Width, sd.Height, g.w, g.h)
		}
		// DuplicateOutput returns BGRA8. Unexpected FP16/R10 surfaces must
		// never be passed unconverted to this SDR NV12/MFT pipeline.
		if sd.Format != g.sourceFmt {
			return false, fmt.Errorf("DXGI desktop fmt=%d unsupported", sd.Format)
		}
	}
	g.dc.Call(47, g.source, tex) // CopyResource, no staging texture or CPU mapping.
	return true, nil
}

type processorStream struct {
	Enable, Index, Field, Past, Future                          uint32
	Previous, Input, Next, PreviousRight, InputRight, NextRight *wincom.Object
}

func (g *desktopGPU) convert(sample *wincom.Object) error {
	b, e := sample.GetObject("GetBufferByIndex", 40, 0)
	if e != nil {
		return e
	}
	defer b.Release()
	dx, e := b.QueryInterface(&iidDXGIBuffer)
	if e != nil {
		return e
	}
	defer dx.Release()
	tex, e := dx.GetObject("GetResource", 3, unsafe.Pointer(&iidID3D11Texture2D))
	if e != nil {
		return e
	}
	defer tex.Release()
	var index uint32
	if e = dx.Invoke("GetSubresourceIndex", 4, unsafe.Pointer(&index)); e != nil {
		return e
	}
	return g.convertTexture(tex, index)
}

func (g *desktopGPU) convertTexture(tex *wincom.Object, index uint32) error {
	ov := [4]uint32{1, 0, 0, 0}
	var desc d3d11Texture2DDesc
	tex.Call(10, unsafe.Pointer(&desc))
	expected := uint32(103) // NV12
	if g.hdr10 {
		expected = dxgiP010
	}
	if desc.Format != expected {
		return fmt.Errorf("allocator returned DXGI format %d, expected %d", desc.Format, expected)
	}
	if desc.ArraySize > 1 {
		ov = [4]uint32{2, 0, index, 1}
	}
	view, e := g.video.GetObject("CreateVideoProcessorOutputView", 9, tex, g.enum, unsafe.Pointer(&ov))
	if e != nil {
		return e
	}
	defer view.Release()
	s := processorStream{Enable: 1, Input: g.input, Field: g.serial}
	g.serial++
	return g.vc.Invoke("VideoProcessorBlt", 53, g.processor, view, s.Field, 1, unsafe.Pointer(&s))
}
