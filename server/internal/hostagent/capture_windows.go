//go:build windows

package hostagent

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/pion/webrtc/v4/pkg/media"
)

// Zero-CGO native Windows DXGI Desktop Duplication / GDI + Media Foundation MFT H.264 encoder.
var (
	d3d11DLL  = syscall.NewLazyDLL("d3d11.dll")
	mfplatDLL = syscall.NewLazyDLL("mfplat.dll")
	ole32DLL  = syscall.NewLazyDLL("ole32.dll")
	gdi32DLL  = syscall.NewLazyDLL("gdi32.dll")

	procD3D11CreateDevice       = d3d11DLL.NewProc("D3D11CreateDevice")
	procMFStartup               = mfplatDLL.NewProc("MFStartup")
	procMFShutdown              = mfplatDLL.NewProc("MFShutdown")
	procMFTEnumEx               = mfplatDLL.NewProc("MFTEnumEx")
	procMFCreateMediaType       = mfplatDLL.NewProc("MFCreateMediaType")
	procMFCreateSample          = mfplatDLL.NewProc("MFCreateSample")
	procMFCreateMemoryBuffer    = mfplatDLL.NewProc("MFCreateMemoryBuffer")
	procCoInitializeEx          = ole32DLL.NewProc("CoInitializeEx")
	procCoTaskMemFree           = ole32DLL.NewProc("CoTaskMemFree")
	procSetProcessDPIAware      = user32.NewProc("SetProcessDPIAware")
	procGetDC                   = user32.NewProc("GetDC")
	procReleaseDC               = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC      = gdi32DLL.NewProc("CreateCompatibleDC")
	procDeleteDC                = gdi32DLL.NewProc("DeleteDC")
	procCreateDIBSection        = gdi32DLL.NewProc("CreateDIBSection")
	procSelectObject            = gdi32DLL.NewProc("SelectObject")
	procBitBlt                  = gdi32DLL.NewProc("BitBlt")
	procDeleteObject            = gdi32DLL.NewProc("DeleteObject")
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	iidIDXGIDevice            = guid{0x54ec77fa, 0x1377, 0x44e6, [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}
	iidIDXGIOutput1           = guid{0x00cddea8, 0x939b, 0x4b83, [8]byte{0xa3, 0x40, 0xa6, 0x85, 0x22, 0x66, 0x66, 0xcc}}
	iidID3D11Texture2D        = guid{0x6f15aaf2, 0xd208, 0x4e89, [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
	iidIMFTransform               = guid{0xbf94c121, 0x5b05, 0x4e6f, [8]byte{0x80, 0x00, 0xba, 0x59, 0x89, 0x61, 0x41, 0x4d}}
	iidICodecAPI                  = guid{0x901db4c7, 0x31ce, 0x41a2, [8]byte{0x85, 0xdc, 0x8f, 0xa0, 0xbf, 0x41, 0xb8, 0xda}}
	mfCategoryVideoEncoder        = guid{0xf79eac7d, 0xe545, 0x4387, [8]byte{0xbd, 0xee, 0xd6, 0x47, 0xd7, 0xbd, 0xe4, 0x2a}}
	mfMediaTypeVideo              = guid{0x73646976, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatH264             = guid{0x34363248, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatNV12             = guid{0x3231564e, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfMtMajorType                 = guid{0x48eba18e, 0xf8c9, 0x4687, [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	mfMtSubtype                   = guid{0xf7e34c9a, 0x42e8, 0x4714, [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	mfMtAvgBitrate                = guid{0x20332624, 0xfb0d, 0x4d9e, [8]byte{0xbd, 0x0d, 0xcb, 0xf6, 0x78, 0x6c, 0x10, 0x2e}}
	mfMtInterlaceMode             = guid{0xe2724bb8, 0xe676, 0x4806, [8]byte{0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4f, 0xdc}}
	mfMtFrameSize                 = guid{0x1652c33d, 0xd6b2, 0x4012, [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	mfMtFrameRate                 = guid{0xc459a2e8, 0x3d2c, 0x4e44, [8]byte{0xb1, 0x32, 0xfe, 0xe5, 0x15, 0x6c, 0x7b, 0xb0}}
	mfMtPixelAspectRatio          = guid{0xc6376a1e, 0x8d0a, 0x4027, [8]byte{0xbe, 0x45, 0x6d, 0x9a, 0x0a, 0xd3, 0x9b, 0xb6}}
	mfMtMpeg2Profile              = guid{0xad76a80b, 0x2d5c, 0x4e0b, [8]byte{0xb3, 0x75, 0x64, 0xe5, 0x20, 0x13, 0x70, 0x36}}
	mfLowLatency                  = guid{0x9c27891a, 0xed7a, 0x40e1, [8]byte{0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}}
	codecApiAVEncMPVDefaultBP     = guid{0xb743497c, 0x0013, 0x4e03, [8]byte{0xa0, 0x46, 0x98, 0xe8, 0x3c, 0xc3, 0x3b, 0x66}}
	codecApiAVEncMPVGOPSize       = guid{0x95f31b26, 0x95a4, 0x41aa, [8]byte{0x93, 0x03, 0x24, 0x6a, 0x7f, 0xc6, 0xee, 0xf1}}
	codecApiAVEncVideoForceKeyFrame = guid{0x398c1b98, 0x8353, 0x475a, [8]byte{0x9e, 0xf2, 0x8f, 0x26, 0x5d, 0x26, 0x03, 0x45}}
)

type comObj struct {
	vtbl *[128]uintptr
}

func (c *comObj) call(slot int, args ...uintptr) uintptr {
	all := make([]uintptr, 1+len(args))
	all[0] = uintptr(unsafe.Pointer(c))
	copy(all[1:], args)
	var r1 uintptr
	switch len(all) {
	case 1:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], all[0])
	case 2:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], all[0], all[1])
	case 3:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], all[0], all[1], all[2])
	case 4:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], all[0], all[1], all[2], all[3])
	case 5:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], all[0], all[1], all[2], all[3], all[4])
	case 6:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], all[0], all[1], all[2], all[3], all[4], all[5])
	case 7:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], all[0], all[1], all[2], all[3], all[4], all[5], all[6])
	default:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], all...)
	}
	return r1
}

func (c *comObj) release() {
	if c != nil {
		c.call(2)
	}
}

func (c *comObj) queryInterface(iid *guid) (*comObj, error) {
	var out *comObj
	hr := c.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 || out == nil {
		return nil, fmt.Errorf("QueryInterface hr=0x%08x", uint32(hr))
	}
	return out, nil
}

type d3d11Texture2DDesc struct {
	Width          uint32
	Height         uint32
	MipLevels      uint32
	ArraySize      uint32
	Format         uint32
	SampleCount    uint32
	SampleQuality  uint32
	Usage          uint32
	BindFlags      uint32
	CPUAccessFlags uint32
	MiscFlags      uint32
}

type d3d11MappedSubresource struct {
	PData      uintptr
	RowPitch   uint32
	DepthPitch uint32
}

type dxgiOutduplFrameInfo struct {
	LastPresentTime           int64
	LastMouseUpdateTime       int64
	AccumulatedFrames         uint32
	RectsCoalesced            int32
	ProtectedContentMaskedOut int32
	PointerPosition           [12]byte
	TotalMetadataBufferSize   uint32
	PointerShapeBufferSize    uint32
}

type mftRegisterTypeInfo struct {
	GuidMajorType guid
	GuidSubtype   guid
}

type mftOutputDataBuffer struct {
	DwStreamID uint32
	PSample    *comObj
	DwStatus   uint32
	PEvents    *comObj
}

type mftOutputStreamInfo struct {
	DwFlags     uint32
	CbSize      uint32
	CbAlignment uint32
}

type variantUI4 struct {
	Vt  uint16
	_   [3]uint16
	Val uint32
	_   [3]uint32
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

var winKeyframeReq atomic.Bool

// StartScreenCapture attempts native Windows DXGI Desktop Duplication + Media Foundation H.264 MFT,
// falls back to GDI BitBlt + Media Foundation MFT, then ffmpeg if MFT is unavailable.
func RequestScreenKeyframe() {
	winKeyframeReq.Store(true)
}

func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, _ SampleWriter, _ uint32, fps int, bitrateKbps int) {
	StartScreenCapture(ctx, track, fps, bitrateKbps)
}

func computeWindowsEncodeSize(srcW, srcH int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return 1920, 1080
	}
	encW, encH := srcW, srcH
	const maxW, maxH = 1920, 1088
	if encW > maxW || encH > maxH {
		if encW*maxH >= encH*maxW {
			encH = encH * maxW / encW
			encW = maxW
		} else {
			encW = encW * maxH / encH
			encH = maxH
		}
	}
	encW &^= 1
	encH &^= 1
	if encW < 320 {
		encW = 320
	}
	if encH < 240 {
		encH = 240
	}
	return encW, encH
}

func StartScreenCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	if fps <= 0 {
		fps = 60
	}
	if fps > 60 {
		fps = 60
	}
	if bitrateKbps <= 0 {
		bitrateKbps = 8000
	}

	dxgiErr := runNativeWindowsDXGIMFT(ctx, track, fps, bitrateKbps)
	if ctx.Err() != nil {
		return
	}
	if dxgiErr != nil {
		log.Printf("[capture] native DXGI+MFT stopped (%v); trying GDI+MFT fallback", dxgiErr)
	}
	gdiErr := runNativeWindowsGDIMFT(ctx, track, fps, bitrateKbps)
	if ctx.Err() != nil {
		return
	}
	if gdiErr != nil {
		log.Printf("[capture] native GDI+MFT unavailable (%v); trying ffmpeg fallback", gdiErr)
		ReportCaptureStatus("error", fmt.Sprintf("DXGI: %v | GDI: %v", dxgiErr, gdiErr))
		startFFmpegCapture(ctx, track, fps, bitrateKbps)
	}
}

func runNativeWindowsDXGIMFT(ctx context.Context, track SampleWriter, fps, bitrateKbps int) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, _, _ = procSetProcessDPIAware.Call()
	_, _, _ = procCoInitializeEx.Call(0, 0x0)
	if hr, _, _ := procMFStartup.Call(0x00020070, 0); int32(hr) < 0 {
		return fmt.Errorf("MFStartup hr=0x%08x", uint32(hr))
	}
	defer procMFShutdown.Call()

	var d3dDev, d3dCtx *comObj
	hr, _, _ := procD3D11CreateDevice.Call(
		0, 1, 0, 0x20, 0, 0, 7,
		uintptr(unsafe.Pointer(&d3dDev)), 0, uintptr(unsafe.Pointer(&d3dCtx)),
	)
	if int32(hr) < 0 || d3dDev == nil || d3dCtx == nil {
		return fmt.Errorf("D3D11CreateDevice hr=0x%08x", uint32(hr))
	}
	defer d3dDev.release()
	defer d3dCtx.release()

	dxgiDev, err := d3dDev.queryInterface(&iidIDXGIDevice)
	if err != nil {
		return err
	}
	defer dxgiDev.release()

	var adapter *comObj
	if hr := dxgiDev.call(7, uintptr(unsafe.Pointer(&adapter))); int32(hr) < 0 || adapter == nil {
		return fmt.Errorf("GetAdapter hr=0x%08x", uint32(hr))
	}
	defer adapter.release()

	var output *comObj
	if hr := adapter.call(7, 0, uintptr(unsafe.Pointer(&output))); int32(hr) < 0 || output == nil {
		return fmt.Errorf("EnumOutputs hr=0x%08x", uint32(hr))
	}
	defer output.release()

	output1, err := output.queryInterface(&iidIDXGIOutput1)
	if err != nil {
		return err
	}
	defer output1.release()

	var dupl *comObj
	// IDXGIOutput1::DuplicateOutput is vtable slot 22.
	if hr := output1.call(22, uintptr(unsafe.Pointer(d3dDev)), uintptr(unsafe.Pointer(&dupl))); int32(hr) < 0 || dupl == nil {
		return fmt.Errorf("DuplicateOutput hr=0x%08x", uint32(hr))
	}
	defer dupl.release()

	width, height := PrimaryScreenInfo()
	width &^= 1
	height &^= 1
	encW, encH := computeWindowsEncodeSize(width, height)

	var stagingTex *comObj
	defer func() {
		if stagingTex != nil {
			stagingTex.release()
		}
	}()

	mft, codecAPI, providesSamples, minOutBufSize, err := createH264EncoderMFT(encW, encH, fps, bitrateKbps)
	if err != nil {
		return err
	}
	defer mft.release()
	if codecAPI != nil {
		defer codecAPI.release()
	}

	log.Printf("[capture] started native Windows DXGI + Media Foundation H.264 (src=%dx%d, enc=%dx%d @ %d fps, %d kbps, providesSamples=%v, minBuf=%d)", width, height, encW, encH, fps, bitrateKbps, providesSamples, minOutBufSize)
	ReportCaptureStatus("ok", fmt.Sprintf("DXGI+MFT %dx%d@%dfps", encW, encH, fps))

	nv12Size := encW * encH * 3 / 2
	nv12Buf := make([]byte, nv12Size)
	frameDur := time.Second / time.Duration(fps)
	hnsDur := int64(10_000_000 / fps)
	var frameIdx int64
	var firstFrameLogged bool
	hasFrame := false
	startWait := time.Now()
	var lastSent time.Time

	ticker := time.NewTicker(frameDur)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			var frameInfo dxgiOutduplFrameInfo
			var res *comObj
			hr := dupl.call(8, 16, uintptr(unsafe.Pointer(&frameInfo)), uintptr(unsafe.Pointer(&res)))
			if uint32(hr) == 0x887A0027 || res == nil { // DXGI_ERROR_WAIT_TIMEOUT
				if !hasFrame {
					if time.Since(startWait) > 500*time.Millisecond {
						return fmt.Errorf("dxgi initial frame timeout")
					}
					continue
				}
				if winKeyframeReq.Load() || time.Since(lastSent) >= 500*time.Millisecond {
					encodeAndSendMFTFrame(mft, codecAPI, providesSamples, minOutBufSize, nv12Buf, frameIdx*hnsDur, hnsDur, track, frameDur, &firstFrameLogged)
					frameIdx++
					lastSent = time.Now()
				}
				continue
			}
			if int32(hr) < 0 {
				return fmt.Errorf("AcquireNextFrame hr=0x%08x", uint32(hr))
			}

			tex, qErr := res.queryInterface(&iidID3D11Texture2D)
			res.release()
			if qErr == nil {
				var texDesc d3d11Texture2DDesc
				// ID3D11Texture2D::GetDesc is vtable slot 10.
				tex.call(10, uintptr(unsafe.Pointer(&texDesc)))
				if texDesc.Format != 87 || int(texDesc.Width) != width || int(texDesc.Height) != height {
					tex.release()
					dupl.call(14)
					return fmt.Errorf("dxgi texture mismatch %dx%d fmt=%d vs screen %dx%d", texDesc.Width, texDesc.Height, texDesc.Format, width, height)
				}
				if stagingTex == nil {
					stagingDesc := d3d11Texture2DDesc{
						Width:          texDesc.Width,
						Height:         texDesc.Height,
						MipLevels:      1,
						ArraySize:      1,
						Format:         texDesc.Format,
						SampleCount:    1,
						Usage:          3, // D3D11_USAGE_STAGING
						CPUAccessFlags: 0x20000,
					}
					if hrTex := d3dDev.call(5, uintptr(unsafe.Pointer(&stagingDesc)), 0, uintptr(unsafe.Pointer(&stagingTex))); int32(hrTex) < 0 || stagingTex == nil {
						tex.release()
						dupl.call(14)
						return fmt.Errorf("CreateTexture2D staging hr=0x%08x", uint32(hrTex))
					}
				}
				// ID3D11DeviceContext::CopyResource (slot 47)
				d3dCtx.call(47, uintptr(unsafe.Pointer(stagingTex)), uintptr(unsafe.Pointer(tex)))
				tex.release()

				var mapped d3d11MappedSubresource
				// ID3D11DeviceContext::Map (slot 14, D3D11_MAP_READ = 1)
				if hr := d3dCtx.call(14, uintptr(unsafe.Pointer(stagingTex)), 0, 1, 0, uintptr(unsafe.Pointer(&mapped))); int32(hr) >= 0 && mapped.PData != 0 {
					bgraPtrToNV12Scaled(mapped.PData, int(mapped.RowPitch), width, height, encW, encH, nv12Buf)
					// ID3D11DeviceContext::Unmap (slot 15)
					d3dCtx.call(15, uintptr(unsafe.Pointer(stagingTex)), 0)
					encodeAndSendMFTFrame(mft, codecAPI, providesSamples, minOutBufSize, nv12Buf, frameIdx*hnsDur, hnsDur, track, frameDur, &firstFrameLogged)
					hasFrame = true
					lastSent = time.Now()
					frameIdx++
				}
			}
			// IDXGIOutputDuplication::ReleaseFrame (slot 14)
			dupl.call(14)
		}
	}
}

func runNativeWindowsGDIMFT(ctx context.Context, track SampleWriter, fps, bitrateKbps int) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, _, _ = procSetProcessDPIAware.Call()
	_, _, _ = procCoInitializeEx.Call(0, 0x0)
	if hr, _, _ := procMFStartup.Call(0x00020070, 0); int32(hr) < 0 {
		return fmt.Errorf("MFStartup hr=0x%08x", uint32(hr))
	}
	defer procMFShutdown.Call()

	srcW, srcH := PrimaryScreenInfo()
	srcW &^= 1
	srcH &^= 1
	encW, encH := computeWindowsEncodeSize(srcW, srcH)

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return fmt.Errorf("GetDC failed")
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(memDC)

	bmi := bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:       int32(srcW),
		BiHeight:      -int32(srcH), // top-down DIB
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: 0, // BI_RGB
	}
	var dibBits uintptr
	hBmp, _, _ := procCreateDIBSection.Call(
		screenDC,
		uintptr(unsafe.Pointer(&bmi)),
		0, // DIB_RGB_COLORS
		uintptr(unsafe.Pointer(&dibBits)),
		0,
		0,
	)
	if hBmp == 0 || dibBits == 0 {
		return fmt.Errorf("CreateDIBSection failed")
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, _ := procSelectObject.Call(memDC, hBmp)
	defer procSelectObject.Call(memDC, oldObj)

	mft, codecAPI, providesSamples, minOutBufSize, err := createH264EncoderMFT(encW, encH, fps, bitrateKbps)
	if err != nil {
		return err
	}
	defer mft.release()
	if codecAPI != nil {
		defer codecAPI.release()
	}

	log.Printf("[capture] started native Windows GDI + Media Foundation H.264 (src=%dx%d, enc=%dx%d @ %d fps, %d kbps)", srcW, srcH, encW, encH, fps, bitrateKbps)
	ReportCaptureStatus("ok", fmt.Sprintf("GDI+MFT %dx%d@%dfps", encW, encH, fps))

	nv12Size := encW * encH * 3 / 2
	nv12Buf := make([]byte, nv12Size)
	frameDur := time.Second / time.Duration(fps)
	hnsDur := int64(10_000_000 / fps)
	var frameIdx int64
	var firstFrameLogged bool

	ticker := time.NewTicker(frameDur)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			ok, _, _ := procBitBlt.Call(memDC, 0, 0, uintptr(srcW), uintptr(srcH), screenDC, 0, 0, 0x00CC0020) // SRCCOPY
			if ok == 0 {
				return fmt.Errorf("BitBlt failed")
			}
			bgraPtrToNV12Scaled(dibBits, srcW*4, srcW, srcH, encW, encH, nv12Buf)
			encodeAndSendMFTFrame(mft, codecAPI, providesSamples, minOutBufSize, nv12Buf, frameIdx*hnsDur, hnsDur, track, frameDur, &firstFrameLogged)
			frameIdx++
		}
	}
}

func createH264EncoderMFT(width, height, fps, bitrateKbps int) (*comObj, *comObj, bool, uint32, error) {
	inInfo := mftRegisterTypeInfo{GuidMajorType: mfMediaTypeVideo, GuidSubtype: mfVideoFormatNV12}
	outInfo := mftRegisterTypeInfo{GuidMajorType: mfMediaTypeVideo, GuidSubtype: mfVideoFormatH264}

	var activates **comObj
	var count uint32
	// Prefer synchronous MFTs (MFT_ENUM_FLAG_SYNCMFT = 0x1 | SORTANDFILTER = 0x40), else sync/async software/hardware fallback.
	// Hardware MFTs are typically asynchronous and return MF_E_TRANSFORM_ASYNC_LOCKED (0xC00D6D77) on synchronous calls.
	for _, flags := range []uintptr{0x1 | 0x40, 0x1 | 0x2 | 0x40, 0x4 | 0x40} {
		hr, _, _ := procMFTEnumEx.Call(
			uintptr(unsafe.Pointer(&mfCategoryVideoEncoder)),
			flags,
			uintptr(unsafe.Pointer(&inInfo)),
			uintptr(unsafe.Pointer(&outInfo)),
			uintptr(unsafe.Pointer(&activates)),
			uintptr(unsafe.Pointer(&count)),
		)
		if int32(hr) >= 0 && count > 0 && activates != nil {
			break
		}
	}
	if count == 0 || activates == nil {
		return nil, nil, false, 0, fmt.Errorf("no H.264 MFT encoder available")
	}

	actSlice := unsafe.Slice(activates, count)
	defer func() {
		for _, a := range actSlice {
			a.release()
		}
		procCoTaskMemFree.Call(uintptr(unsafe.Pointer(activates)))
	}()

	var mft *comObj
	// IMFActivate::ActivateObject is slot 33
	if hr := actSlice[0].call(33, uintptr(unsafe.Pointer(&iidIMFTransform)), uintptr(unsafe.Pointer(&mft))); int32(hr) < 0 || mft == nil {
		return nil, nil, false, 0, fmt.Errorf("ActivateObject hr=0x%08x", uint32(hr))
	}

	var attrs *comObj
	if hr := mft.call(8, uintptr(unsafe.Pointer(&attrs))); int32(hr) >= 0 && attrs != nil {
		attrs.call(21, uintptr(unsafe.Pointer(&mfLowLatency)), 1)
		attrs.release()
	}

	outType, err := buildVideoMediaType(mfVideoFormatH264, width, height, fps, bitrateKbps, true)
	if err != nil {
		mft.release()
		return nil, nil, false, 0, err
	}
	hrOut := mft.call(16, 0, uintptr(unsafe.Pointer(outType)), 0)
	outType.release()
	if int32(hrOut) < 0 {
		// Retry without fixed profile so MFT selects a compatible profile/level automatically.
		outTypeFallback, err2 := buildVideoMediaType(mfVideoFormatH264, width, height, fps, bitrateKbps, false)
		if err2 != nil {
			mft.release()
			return nil, nil, false, 0, err2
		}
		hrOut = mft.call(16, 0, uintptr(unsafe.Pointer(outTypeFallback)), 0)
		outTypeFallback.release()
		if int32(hrOut) < 0 {
			mft.release()
			return nil, nil, false, 0, fmt.Errorf("SetOutputType hr=0x%08x", uint32(hrOut))
		}
	}

	inType, err := buildVideoMediaType(mfVideoFormatNV12, width, height, fps, 0, false)
	if err != nil {
		mft.release()
		return nil, nil, false, 0, err
	}
	defer inType.release()
	if hr := mft.call(15, 0, uintptr(unsafe.Pointer(inType)), 0); int32(hr) < 0 {
		mft.release()
		return nil, nil, false, 0, fmt.Errorf("SetInputType hr=0x%08x", uint32(hr))
	}

	var outStreamInfo mftOutputStreamInfo
	// IMFTransform::GetOutputStreamInfo is slot 7
	if hr := mft.call(7, 0, uintptr(unsafe.Pointer(&outStreamInfo))); int32(hr) < 0 {
		mft.release()
		return nil, nil, false, 0, fmt.Errorf("GetOutputStreamInfo hr=0x%08x", uint32(hr))
	}
	providesSamples := (outStreamInfo.DwFlags & 0x100) != 0 // MFT_OUTPUT_STREAM_PROVIDES_SAMPLES

	codecAPI, _ := mft.queryInterface(&iidICodecAPI)
	if codecAPI != nil && fps > 0 {
		// VT_UI4 = 19; set keyframe interval to 1 second for quick WebRTC recovery.
		gop := variantUI4{Vt: 19, Val: uint32(fps)}
		codecAPI.call(9, uintptr(unsafe.Pointer(&codecApiAVEncMPVGOPSize)), uintptr(unsafe.Pointer(&gop)))
	}

	// MFT_MESSAGE_NOTIFY_BEGIN_STREAMING (0x10000000) & MFT_MESSAGE_NOTIFY_START_OF_STREAM (0x10000003)
	mft.call(23, 0x10000000, 0)
	mft.call(23, 0x10000003, 0)
	return mft, codecAPI, providesSamples, outStreamInfo.CbSize, nil
}

func buildVideoMediaType(subtype guid, width, height, fps, bitrateKbps int, includeProfile bool) (*comObj, error) {
	var mt *comObj
	if hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt))); int32(hr) < 0 || mt == nil {
		return nil, fmt.Errorf("MFCreateMediaType hr=0x%08x", uint32(hr))
	}
	// IMFAttributes::SetGUID = 24, SetUINT32 = 21, SetUINT64 = 22
	mt.call(24, uintptr(unsafe.Pointer(&mfMtMajorType)), uintptr(unsafe.Pointer(&mfMediaTypeVideo)))
	mt.call(24, uintptr(unsafe.Pointer(&mfMtSubtype)), uintptr(unsafe.Pointer(&subtype)))
	mt.call(21, uintptr(unsafe.Pointer(&mfMtInterlaceMode)), 2) // MFVideoInterlace_Progressive
	frameSize := (uint64(uint32(width)) << 32) | uint64(uint32(height))
	mt.call(22, uintptr(unsafe.Pointer(&mfMtFrameSize)), uintptr(frameSize))
	frameRate := (uint64(uint32(fps)) << 32) | 1
	mt.call(22, uintptr(unsafe.Pointer(&mfMtFrameRate)), uintptr(frameRate))
	par := (uint64(1) << 32) | 1
	mt.call(22, uintptr(unsafe.Pointer(&mfMtPixelAspectRatio)), uintptr(par))
	if bitrateKbps > 0 {
		mt.call(21, uintptr(unsafe.Pointer(&mfMtAvgBitrate)), uintptr(bitrateKbps*1000))
		if includeProfile {
			mt.call(21, uintptr(unsafe.Pointer(&mfMtMpeg2Profile)), 66) // eAVEncH264VProfile_Base
		}
	}
	return mt, nil
}

func encodeAndSendMFTFrame(mft, codecAPI *comObj, providesSamples bool, minOutBufSize uint32, nv12 []byte, ptsHns, durHns int64, track SampleWriter, frameDur time.Duration, firstFrameLogged *bool) {
	if codecAPI != nil && winKeyframeReq.Swap(false) {
		forceKF := variantUI4{Vt: 19, Val: 1}
		codecAPI.call(9, uintptr(unsafe.Pointer(&codecApiAVEncVideoForceKeyFrame)), uintptr(unsafe.Pointer(&forceKF)))
	}
	var buf *comObj
	if hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(len(nv12)), uintptr(unsafe.Pointer(&buf))); int32(hr) < 0 || buf == nil {
		return
	}
	defer buf.release()

	var rawPtr uintptr
	if hr := buf.call(3, uintptr(unsafe.Pointer(&rawPtr)), 0, 0); int32(hr) < 0 || rawPtr == 0 {
		return
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(rawPtr)), len(nv12))
	copy(dst, nv12)
	buf.call(4) // Unlock
	buf.call(6, uintptr(len(nv12)))

	var sample *comObj
	if hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample))); int32(hr) < 0 || sample == nil {
		return
	}
	defer sample.release()

	sample.call(42, uintptr(unsafe.Pointer(buf)))       // AddBuffer
	sample.call(36, uintptr(ptsHns))                    // SetSampleTime
	sample.call(38, uintptr(durHns))                    // SetSampleDuration

	if hr := mft.call(24, 0, uintptr(unsafe.Pointer(sample)), 0); int32(hr) < 0 {
		return
	}

	allocSize := minOutBufSize
	if allocSize < 1024*1024 {
		allocSize = 1024 * 1024
	}

	for {
		var outBuf mftOutputDataBuffer
		if !providesSamples {
			var allocSample *comObj
			if hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&allocSample))); int32(hr) < 0 || allocSample == nil {
				break
			}
			var allocBuf *comObj
			if hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(allocSize), uintptr(unsafe.Pointer(&allocBuf))); int32(hr) < 0 || allocBuf == nil {
				allocSample.release()
				break
			}
			allocSample.call(42, uintptr(unsafe.Pointer(allocBuf))) // AddBuffer
			allocBuf.release()
			outBuf.PSample = allocSample
		}

		var status uint32
		hr := mft.call(25, 0, 1, uintptr(unsafe.Pointer(&outBuf)), uintptr(unsafe.Pointer(&status)))
		// MF_E_TRANSFORM_NEED_MORE_INPUT (0xC00D6D72)
		if uint32(hr) == 0xC00D6D72 || int32(hr) < 0 || outBuf.PSample == nil {
			if outBuf.PSample != nil {
				outBuf.PSample.release()
			}
			if outBuf.PEvents != nil {
				outBuf.PEvents.release()
			}
			break
		}
		var outMediaBuf *comObj
		if hr2 := outBuf.PSample.call(41, uintptr(unsafe.Pointer(&outMediaBuf))); int32(hr2) >= 0 && outMediaBuf != nil {
			var ptr uintptr
			var curLen uint32
			if hr3 := outMediaBuf.call(3, uintptr(unsafe.Pointer(&ptr)), 0, uintptr(unsafe.Pointer(&curLen))); int32(hr3) >= 0 && ptr != 0 && curLen > 0 {
				raw := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), curLen)
				pkt := make([]byte, curLen)
				copy(pkt, raw)
				outMediaBuf.call(4)
				if !*firstFrameLogged {
					*firstFrameLogged = true
					log.Printf("[capture] Windows MFT first H.264 frame encoded (%d bytes)", curLen)
				}
				_ = track.WriteSample(media.Sample{Data: pkt, Duration: frameDur})
			}
			outMediaBuf.release()
		}
		outBuf.PSample.release()
		if outBuf.PEvents != nil {
			outBuf.PEvents.release()
		}
	}
}

func bgraPtrToNV12Scaled(srcPtr uintptr, pitch, srcW, srcH, dstW, dstH int, nv12 []byte) {
	if srcW == dstW && srcH == dstH {
		bgraPtrToNV12(srcPtr, pitch, dstW, dstH, nv12)
		return
	}
	yPlane := nv12[:dstW*dstH]
	uvPlane := nv12[dstW*dstH:]
	src := unsafe.Slice((*byte)(unsafe.Pointer(srcPtr)), pitch*srcH)

	for dy := 0; dy < dstH; dy++ {
		sy := dy * srcH / dstH
		row := src[sy*pitch : sy*pitch+srcW*4]
		yRow := yPlane[dy*dstW : (dy+1)*dstW]
		evenY := dy%2 == 0
		for dx := 0; dx < dstW; dx++ {
			sx := dx * srcW / dstW
			b := int(row[sx*4])
			g := int(row[sx*4+1])
			r := int(row[sx*4+2])
			yv := ((66*r + 129*g + 25*b + 128) >> 8) + 16
			if yv < 0 {
				yv = 0
			} else if yv > 255 {
				yv = 255
			}
			yRow[dx] = byte(yv)
			if evenY && dx%2 == 0 {
				uvIdx := (dy/2)*dstW + dx
				u := ((-38*r - 74*g + 112*b + 128) >> 8) + 128
				v := ((112*r - 94*g - 18*b + 128) >> 8) + 128
				if u < 0 {
					u = 0
				} else if u > 255 {
					u = 255
				}
				if v < 0 {
					v = 0
				} else if v > 255 {
					v = 255
				}
				uvPlane[uvIdx] = byte(u)
				uvPlane[uvIdx+1] = byte(v)
			}
		}
	}
}

func bgraPtrToNV12(srcPtr uintptr, pitch, width, height int, nv12 []byte) {
	yPlane := nv12[:width*height]
	uvPlane := nv12[width*height:]
	src := unsafe.Slice((*byte)(unsafe.Pointer(srcPtr)), pitch*height)

	for y := 0; y < height; y++ {
		row := src[y*pitch : y*pitch+width*4]
		yRow := yPlane[y*width : (y+1)*width]
		for x := 0; x < width; x++ {
			b := int(row[x*4])
			g := int(row[x*4+1])
			r := int(row[x*4+2])
			yv := ((66*r + 129*g + 25*b + 128) >> 8) + 16
			if yv < 0 {
				yv = 0
			} else if yv > 255 {
				yv = 255
			}
			yRow[x] = byte(yv)
			if y%2 == 0 && x%2 == 0 {
				uvIdx := (y/2)*width + x
				u := ((-38*r - 74*g + 112*b + 128) >> 8) + 128
				v := ((112*r - 94*g - 18*b + 128) >> 8) + 128
				if u < 0 {
					u = 0
				} else if u > 255 {
					u = 255
				}
				if v < 0 {
					v = 0
				} else if v > 255 {
					v = 255
				}
				uvPlane[uvIdx] = byte(u)
				uvPlane[uvIdx+1] = byte(v)
			}
		}
	}
}
