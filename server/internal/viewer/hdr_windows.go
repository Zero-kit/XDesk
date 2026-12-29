//go:build windows

package viewer

import (
	"errors"
	"log"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"xdesk/server/internal/winvideo"
)

var (
	createDXGIFactory1 = syscall.NewLazyDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	iidOutput6         = guid{0x068346e8, 0xaaec, 0x4b84, [8]byte{0xad, 0xd7, 0x13, 0x7f, 0x51, 0x3f, 0x77, 0xa1}}
	iidSwapChain3      = guid{0x94d99bdb, 0xf1f8, 0x4ab0, [8]byte{0xb2, 0x36, 0x7d, 0xa0, 0x17, 0x0e, 0xda, 0xb1}}
	iidVideoDevice     = guid{0x10ec4d5b, 0x975a, 0x4689, [8]byte{0xb9, 0xe4, 0xd0, 0xaa, 0xc3, 0x0f, 0xe3, 0x33}}
	hevcMain10Profile  = guid{0x107af0e0, 0xef1a, 0x4d19, [8]byte{0xab, 0xa8, 0x67, 0xa1, 0x63, 0x07, 0x3d, 0x13}}
)

// Only the render goroutine touches DXGI objects. Window messages flag a
// possible output change without waiting for the driver.
type winHDRRenderer struct {
	outputDirty     atomic.Bool
	outputFactory   *comObj
	nextOutputCheck time.Time
	hdrMonitor      uintptr
	psP010          *comObj
	planarP010      bool
	swapPQ          bool
}

func (r *winRenderer) invalidateOutput() {
	r.outputDirty.Store(true)
	r.wakeRender()
}

// The window doesn't exist yet at viewer startup. Offer HDR only if Windows
// has an active HDR output. Before presenting, check the actual HWND, D3D
// device, P010 decoder output, frame metadata and swap-chain color space.
func NativeHDR10Supported() bool {
	factory := hdrDisplayFactory(0)
	if factory == nil {
		log.Print("[viewer/win] no active HDR10 output, using SDR")
		return false
	}
	factory.release()
	return true
}

// A factory captures a snapshot of display settings. Return a reference only
// when the requested monitor (or any monitor at startup) is in HDR mode.
func hdrDisplayFactory(monitor uintptr) *comObj {
	if unsafe.Sizeof(uintptr(0)) != 8 || createDXGIFactory1.Find() != nil {
		return nil
	}
	var factory *comObj
	hr, _, _ := createDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidIDXGIFactory2)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 || factory == nil {
		return nil
	}
	for i := 0; ; i++ {
		adapter, err := factory.object("EnumAdapters1", 12, i)
		if err != nil {
			factory.release()
			return nil
		}
		ok := hasHDROutput(adapter, monitor)
		adapter.release()
		if ok {
			return factory
		}
	}
}

func hasHDROutput(adapter *comObj, monitor uintptr) bool {
	for i := 0; ; i++ {
		output, err := adapter.object("EnumOutputs", 7, i)
		if err != nil {
			return false
		}
		output6, err := output.queryInterface(&iidOutput6)
		output.release()
		if err != nil {
			continue
		}
		var desc winvideo.OutputDesc1
		err = output6.invoke("GetDesc1", 27, unsafe.Pointer(&desc))
		output6.release()
		if err == nil && (monitor == 0 || monitor == desc.Monitor) && desc.HDR10Active() {
			return true
		}
	}
}

func (r *winRenderer) checkDecoderFormat(profile *guid, format uint32) error {
	video, err := r.dev.queryInterface(&iidVideoDevice)
	if err != nil {
		return err
	}
	defer video.release()
	var supported uint32
	if err = video.invoke("CheckVideoDecoderFormat", 13, unsafe.Pointer(profile), format, unsafe.Pointer(&supported)); err != nil {
		return err
	}
	if supported == 0 {
		return errors.New("hardware decoder output format unavailable")
	}
	return nil
}

func (r *winRenderer) initP010Shader() error {
	if r.psP010 != nil {
		return nil
	}
	if err := r.checkDecoderFormat(&hevcMain10Profile, winvideo.FormatP010); err != nil {
		return err
	}
	blob, err := compileHLSL("PSMainP010", "ps_5_0")
	if err != nil {
		return err
	}
	defer blob.release()
	r.psP010, err = r.dev.object("CreatePixelShader(P010)", 15, blob.call(3), blob.call(4), 0)
	return err
}

func (r *winRenderer) forgetOutput() {
	r.outputFactory.release()
	r.outputFactory = nil
	r.hdrMonitor = 0
}

// Called on display notifications as well as new frames, including on a static desktop.
// Avoid DXGI enumeration during normal playback and while dragging a window
// across the same display.
func (r *winRenderer) outputChanged() bool {
	if !r.swapPQ || !r.mftHDR10 || r.mft == nil {
		return false
	}
	// A new input frame can invalidate the monitor before its transform
	// emits an output. A later draw must recheck it.
	if r.outputFactory == nil {
		return true
	}
	now := time.Now()
	if !r.outputDirty.Swap(false) && now.Before(r.nextOutputCheck) {
		return false
	}
	r.nextOutputCheck = now.Add(time.Second)
	monitor, _, _ := procMonitorFromWindow.Call(r.hwnd, 2)
	if monitor == r.hdrMonitor && uint32(r.outputFactory.call(13)) != 0 { // IDXGIFactory1::IsCurrent
		return false
	}
	r.forgetOutput()
	return true
}

func (r *winRenderer) checkHDRMonitor() bool {
	if r.outputFactory != nil {
		return true
	}
	monitor, _, _ := procMonitorFromWindow.Call(r.hwnd, 2)
	if monitor == 0 {
		return false
	}
	r.outputFactory = hdrDisplayFactory(monitor)
	if r.outputFactory == nil {
		return false
	}
	r.hdrMonitor = monitor
	r.nextOutputCheck = time.Now().Add(time.Second)
	return true
}

// The shader emits full-range PQ RGB. Tag the flip-model buffer explicitly
// before its first Present and restore the default RGB transfer for SDR.
func (r *winRenderer) setSwapColorSpace(hdr bool) error {
	chain, err := r.swapChain.queryInterface(&iidSwapChain3)
	if err != nil {
		return err
	}
	defer chain.release()
	space := uint32(0) // DXGI_COLOR_SPACE_RGB_FULL_G22_NONE_P709
	if hdr {
		space = winvideo.RGBFullPQ2020
		var support uint32
		if err := chain.invoke("CheckColorSpaceSupport", 37, space, unsafe.Pointer(&support)); err != nil {
			return err
		}
		if support&1 == 0 { // DXGI_SWAP_CHAIN_COLOR_SPACE_SUPPORT_FLAG_PRESENT
			return errors.New("swap chain does not support PQ presentation")
		}
	}
	return chain.invoke("SetColorSpace1", 38, space)
}
