//go:build windows

package hostagent

import (
	"context"
	"fmt"
	"log"
	"os"
	"runtime"
	"sync"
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
	mfMtInterlaceMode             = guid{0xe2724bb8, 0xe676, 0x4806, [8]byte{0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd}}
	mfMtFrameSize                 = guid{0x1652c33d, 0xd6b2, 0x4012, [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	mfMtFrameRate                 = guid{0xc459a2e8, 0x3d2c, 0x4e44, [8]byte{0xb1, 0x32, 0xfe, 0xe5, 0x15, 0x6c, 0x7b, 0xb0}}
	mfMtPixelAspectRatio          = guid{0xc6376a1e, 0x8d0a, 0x4027, [8]byte{0xbe, 0x45, 0x6d, 0x9a, 0x0a, 0xd3, 0x9b, 0xb6}}
	mfMtMpeg2Profile              = guid{0xad76a80b, 0x2d5c, 0x4e0b, [8]byte{0xb3, 0x75, 0x64, 0xe5, 0x20, 0x13, 0x70, 0x36}}
	mfLowLatency                  = guid{0x9c27891a, 0xed7a, 0x40e1, [8]byte{0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}}
	codecApiAVEncMPVDefaultBP      = guid{0xb743497c, 0x0013, 0x4e03, [8]byte{0xa0, 0x46, 0x98, 0xe8, 0x3c, 0xc3, 0x3b, 0x66}}
	codecApiAVEncMPVGOPSize        = guid{0x95f31b26, 0x95a4, 0x41aa, [8]byte{0x93, 0x03, 0x24, 0x6a, 0x7f, 0xc6, 0xee, 0xf1}}
	codecApiAVEncVideoForceKeyFrame = guid{0x398c1b98, 0x8353, 0x475a, [8]byte{0x9e, 0xf2, 0x8f, 0x26, 0x5d, 0x26, 0x03, 0x45}}
	codecApiAVEncCommonQuality     = guid{0xfcbf57a3, 0x7ea5, 0x4b0c, [8]byte{0x96, 0x44, 0x69, 0xb4, 0x0c, 0x39, 0xc3, 0x91}}
	codecApiAVEncCommonMeanBitRate = guid{0xf7222374, 0x2144, 0x4815, [8]byte{0xb5, 0x50, 0xa3, 0x7f, 0x8e, 0x12, 0xee, 0x52}}
)

type comObj struct {
	vtbl *[128]uintptr
}

func (c *comObj) call(slot int, args ...any) uintptr {
	var a [8]uintptr
	a[0] = uintptr(unsafe.Pointer(c))
	for i, arg := range args {
		switch v := arg.(type) {
		case unsafe.Pointer:
			a[1+i] = uintptr(v)
		case *comObj:
			a[1+i] = uintptr(unsafe.Pointer(v))
		case uintptr:
			a[1+i] = v
		case int:
			a[1+i] = uintptr(v)
		case uint32:
			a[1+i] = uintptr(v)
		case int64:
			a[1+i] = uintptr(v)
		case uint64:
			a[1+i] = uintptr(v)
		default:
			panic(fmt.Sprintf("unsupported comObj.call arg type %T", arg))
		}
	}
	var r1 uintptr
	switch 1 + len(args) {
	case 1:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0])
	case 2:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1])
	case 3:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2])
	case 4:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2], a[3])
	case 5:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2], a[3], a[4])
	case 6:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2], a[3], a[4], a[5])
	case 7:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2], a[3], a[4], a[5], a[6])
	default:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[:1+len(args)]...)
	}
	runtime.KeepAlive(args)
	return r1
}

func (c *comObj) release() {
	if c != nil {
		c.call(2)
	}
}

func (c *comObj) queryInterface(iid *guid) (*comObj, error) {
	var out *comObj
	hr := c.call(0, unsafe.Pointer(iid), unsafe.Pointer(&out))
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
		return 1920, 1072
	}
	encW, encH := srcW, srcH
	const maxW, maxH = 1920, 1080
	if encW > maxW || encH > maxH {
		if encW*maxH >= encH*maxW {
			encH = encH * maxW / encW
			encW = maxW
		} else {
			encW = encW * maxH / encH
			encH = maxH
		}
	}
	encW &^= 15
	encH &^= 15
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
	if fps > 144 {
		fps = 144
	}
	if bitrateKbps <= 0 {
		bitrateKbps = 8000
	}

	if os.Getenv("XDESK_DISABLE_FFMPEG_HW") != "1" {
		if hwErr := runWindowsFFmpegHardware(ctx, track, fps, bitrateKbps); ctx.Err() != nil {
			return
		} else if hwErr != nil {
			log.Printf("[capture] ffmpeg hw pipeline unavailable (%v); trying native DXGI+MFT", hwErr)
		}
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
	if hr := dxgiDev.call(7, unsafe.Pointer(&adapter)); int32(hr) < 0 || adapter == nil {
		return fmt.Errorf("GetAdapter hr=0x%08x", uint32(hr))
	}
	defer adapter.release()

	var output *comObj
	if hr := adapter.call(7, 0, unsafe.Pointer(&output)); int32(hr) < 0 || output == nil {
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
	if hr := output1.call(22, d3dDev, unsafe.Pointer(&dupl)); int32(hr) < 0 || dupl == nil {
		return fmt.Errorf("DuplicateOutput hr=0x%08x", uint32(hr))
	}
	defer dupl.release()

	width, height := PrimaryScreenInfo()
	width &^= 1
	height &^= 1

	var stagingTex *comObj
	defer func() {
		if stagingTex != nil {
			stagingTex.release()
		}
	}()

	encW, encH, encFPS, mft, codecAPI, providesSamples, minOutBufSize, err := createBestWindowsMFT(width, height, fps, bitrateKbps)
	if err != nil {
		return err
	}
	defer mft.release()
	if codecAPI != nil {
		defer codecAPI.release()
	}

	log.Printf("[capture] started native Windows DXGI + Media Foundation H.264 (src=%dx%d, enc=%dx%d @ %d fps, %d kbps, providesSamples=%v, minBuf=%d)", width, height, encW, encH, encFPS, bitrateKbps, providesSamples, minOutBufSize)
	ReportCaptureStatus("ok", fmt.Sprintf("DXGI+MFT %dx%d@%dfps", encW, encH, encFPS))
	ReportVideoRotation(0)

	nv12Size := encW * encH * 3 / 2
	nv12Buf := make([]byte, nv12Size)
	frameDur := time.Second / time.Duration(encFPS)
	hnsDur := int64(10_000_000 / encFPS)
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
			hr := dupl.call(8, 16, unsafe.Pointer(&frameInfo), unsafe.Pointer(&res))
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
				tex.call(10, unsafe.Pointer(&texDesc))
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
					if hrTex := d3dDev.call(5, unsafe.Pointer(&stagingDesc), 0, unsafe.Pointer(&stagingTex)); int32(hrTex) < 0 || stagingTex == nil {
						tex.release()
						dupl.call(14)
						return fmt.Errorf("CreateTexture2D staging hr=0x%08x", uint32(hrTex))
					}
				}
				// ID3D11DeviceContext::CopyResource (slot 47)
				d3dCtx.call(47, stagingTex, tex)
				tex.release()

				var mapped d3d11MappedSubresource
				// ID3D11DeviceContext::Map (slot 14, D3D11_MAP_READ = 1)
				if hr := d3dCtx.call(14, stagingTex, 0, 1, 0, unsafe.Pointer(&mapped)); int32(hr) >= 0 && mapped.PData != 0 {
					bgraPtrToNV12Scaled(mapped.PData, int(mapped.RowPitch), width, height, encW, encH, nv12Buf)
					// ID3D11DeviceContext::Unmap (slot 15)
					d3dCtx.call(15, stagingTex, 0)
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

	encW, encH, encFPS, mft, codecAPI, providesSamples, minOutBufSize, err := createBestWindowsMFT(srcW, srcH, fps, bitrateKbps)
	if err != nil {
		return err
	}
	defer mft.release()
	if codecAPI != nil {
		defer codecAPI.release()
	}

	log.Printf("[capture] started native Windows GDI + Media Foundation H.264 (src=%dx%d, enc=%dx%d @ %d fps, %d kbps)", srcW, srcH, encW, encH, encFPS, bitrateKbps)
	ReportCaptureStatus("ok", fmt.Sprintf("GDI+MFT %dx%d@%dfps", encW, encH, encFPS))
	ReportVideoRotation(0)

	nv12Size := encW * encH * 3 / 2
	nv12Buf := make([]byte, nv12Size)
	frameDur := time.Second / time.Duration(encFPS)
	hnsDur := int64(10_000_000 / encFPS)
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

func createBestWindowsMFT(srcW, srcH, fps, bitrateKbps int) (encW, encH, encFPS int, mft, codecAPI *comObj, providesSamples bool, minOutBufSize uint32, err error) {
	fpsCandidates := []int{fps}
	if fps > 60 {
		fpsCandidates = append(fpsCandidates, 60)
	}

	type dimCandidate struct{ w, h int }
	var dims []dimCandidate
	natW, natH := srcW&^15, srcH&^15
	if natW >= 320 && natH >= 240 {
		dims = append(dims, dimCandidate{natW, natH})
	}
	fbW, fbH := computeWindowsEncodeSize(srcW, srcH)
	if fbW != natW || fbH != natH {
		dims = append(dims, dimCandidate{fbW, fbH})
	}

	for _, d := range dims {
		for _, tryFPS := range fpsCandidates {
			m, c, ps, minBuf, e := createH264EncoderMFT(d.w, d.h, tryFPS, bitrateKbps)
			if e == nil {
				return d.w, d.h, tryFPS, m, c, ps, minBuf, nil
			}
			err = e
			log.Printf("[capture] Windows MFT %dx%d@%dfps unavailable (%v)", d.w, d.h, tryFPS, e)
		}
	}
	return 0, 0, 0, nil, nil, false, 0, err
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
	if hr := actSlice[0].call(33, unsafe.Pointer(&iidIMFTransform), unsafe.Pointer(&mft)); int32(hr) < 0 || mft == nil {
		return nil, nil, false, 0, fmt.Errorf("ActivateObject hr=0x%08x", uint32(hr))
	}

	var attrs *comObj
	if hr := mft.call(8, unsafe.Pointer(&attrs)); int32(hr) >= 0 && attrs != nil {
		attrs.call(21, unsafe.Pointer(&mfLowLatency), 1)
		attrs.release()
	}

	// CMSH264EncoderMFT requires MF_MT_MPEG2_PROFILE on H.264 output type (omitting returns MF_E_ATTRIBUTENOTFOUND 0xC00D36E6).
	// Prefer High (100) for sharpest desktop text, falling back to Main (77) and Base (66).
	var hrOut uintptr
	var firstHr uintptr
	outSet := false
	for _, profile := range []uint32{100, 77, 66} {
		outType, err := buildVideoMediaType(mfVideoFormatH264, width, height, fps, bitrateKbps, profile)
		if err != nil {
			mft.release()
			return nil, nil, false, 0, err
		}
		hrOut = mft.call(16, 0, outType, 0)
		outType.release()
		if firstHr == 0 {
			firstHr = hrOut
		}
		if int32(hrOut) >= 0 {
			outSet = true
			break
		}
	}
	if !outSet {
		mft.release()
		return nil, nil, false, 0, fmt.Errorf("SetOutputType(%dx%d@%dfps) hr=0x%08x", width, height, fps, uint32(firstHr))
	}

	inType, err := buildVideoMediaType(mfVideoFormatNV12, width, height, fps, 0, 0)
	if err != nil {
		mft.release()
		return nil, nil, false, 0, err
	}
	defer inType.release()
	if hr := mft.call(15, 0, inType, 0); int32(hr) < 0 {
		mft.release()
		return nil, nil, false, 0, fmt.Errorf("SetInputType hr=0x%08x", uint32(hr))
	}

	var outStreamInfo mftOutputStreamInfo
	// IMFTransform::GetOutputStreamInfo is slot 7
	if hr := mft.call(7, 0, unsafe.Pointer(&outStreamInfo)); int32(hr) < 0 {
		mft.release()
		return nil, nil, false, 0, fmt.Errorf("GetOutputStreamInfo hr=0x%08x", uint32(hr))
	}
	providesSamples := (outStreamInfo.DwFlags & 0x100) != 0 // MFT_OUTPUT_STREAM_PROVIDES_SAMPLES

	codecAPI, _ := mft.queryInterface(&iidICodecAPI)
	if codecAPI != nil {
		if fps > 0 {
			// VT_UI4 = 19; set keyframe interval to 1 second for quick WebRTC recovery.
			gop := variantUI4{Vt: 19, Val: uint32(fps)}
			codecAPI.call(9, unsafe.Pointer(&codecApiAVEncMPVGOPSize), unsafe.Pointer(&gop))
		}
		if bitrateKbps > 0 {
			meanRate := variantUI4{Vt: 19, Val: uint32(bitrateKbps * 1000)}
			codecAPI.call(9, unsafe.Pointer(&codecApiAVEncCommonMeanBitRate), unsafe.Pointer(&meanRate))
			qVal := uint32(80)
			if bitrateKbps >= 15000 {
				qVal = 95
			} else if bitrateKbps >= 8000 {
				qVal = 90
			}
			quality := variantUI4{Vt: 19, Val: qVal}
			codecAPI.call(9, unsafe.Pointer(&codecApiAVEncCommonQuality), unsafe.Pointer(&quality))
		}
	}

	// MFT_MESSAGE_NOTIFY_BEGIN_STREAMING (0x10000000) & MFT_MESSAGE_NOTIFY_START_OF_STREAM (0x10000003)
	mft.call(23, 0x10000000, 0)
	mft.call(23, 0x10000003, 0)
	return mft, codecAPI, providesSamples, outStreamInfo.CbSize, nil
}

func buildVideoMediaType(subtype guid, width, height, fps, bitrateKbps int, profile uint32) (*comObj, error) {
	var mt *comObj
	if hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt))); int32(hr) < 0 || mt == nil {
		return nil, fmt.Errorf("MFCreateMediaType hr=0x%08x", uint32(hr))
	}
	// IMFAttributes::SetGUID = 24, SetUINT32 = 21, SetUINT64 = 22
	mt.call(24, unsafe.Pointer(&mfMtMajorType), unsafe.Pointer(&mfMediaTypeVideo))
	mt.call(24, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&subtype))
	mt.call(21, unsafe.Pointer(&mfMtInterlaceMode), 2) // MFVideoInterlace_Progressive
	frameSize := (uint64(uint32(width)) << 32) | uint64(uint32(height))
	mt.call(22, unsafe.Pointer(&mfMtFrameSize), frameSize)
	frameRate := (uint64(uint32(fps)) << 32) | 1
	mt.call(22, unsafe.Pointer(&mfMtFrameRate), frameRate)
	par := (uint64(1) << 32) | 1
	mt.call(22, unsafe.Pointer(&mfMtPixelAspectRatio), par)
	if bitrateKbps > 0 {
		mt.call(21, unsafe.Pointer(&mfMtAvgBitrate), bitrateKbps*1000)
	}
	if profile > 0 {
		mt.call(21, unsafe.Pointer(&mfMtMpeg2Profile), profile)
	}
	return mt, nil
}

func encodeAndSendMFTFrame(mft, codecAPI *comObj, providesSamples bool, minOutBufSize uint32, nv12 []byte, ptsHns, durHns int64, track SampleWriter, frameDur time.Duration, firstFrameLogged *bool) {
	if codecAPI != nil && winKeyframeReq.Swap(false) {
		forceKF := variantUI4{Vt: 19, Val: 1}
		codecAPI.call(9, unsafe.Pointer(&codecApiAVEncVideoForceKeyFrame), unsafe.Pointer(&forceKF))
	}
	var buf *comObj
	if hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(len(nv12)), uintptr(unsafe.Pointer(&buf))); int32(hr) < 0 || buf == nil {
		return
	}
	defer buf.release()

	var rawPtr uintptr
	if hr := buf.call(3, unsafe.Pointer(&rawPtr), 0, 0); int32(hr) < 0 || rawPtr == 0 {
		return
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(rawPtr)), len(nv12))
	copy(dst, nv12)
	buf.call(4) // Unlock
	buf.call(6, len(nv12))

	var sample *comObj
	if hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample))); int32(hr) < 0 || sample == nil {
		return
	}
	defer sample.release()

	sample.call(42, buf)    // AddBuffer
	sample.call(36, ptsHns) // SetSampleTime
	sample.call(38, durHns) // SetSampleDuration

	if hr := mft.call(24, 0, sample, 0); int32(hr) < 0 {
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
			allocSample.call(42, allocBuf) // AddBuffer
			allocBuf.release()
			outBuf.PSample = allocSample
		}

		var status uint32
		hr := mft.call(25, 0, 1, unsafe.Pointer(&outBuf), unsafe.Pointer(&status))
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
		if hr2 := outBuf.PSample.call(41, unsafe.Pointer(&outMediaBuf)); int32(hr2) >= 0 && outMediaBuf != nil {
			var ptr uintptr
			var curLen uint32
			if hr3 := outMediaBuf.call(3, unsafe.Pointer(&ptr), 0, unsafe.Pointer(&curLen)); int32(hr3) >= 0 && ptr != 0 && curLen > 0 {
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

	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers < 1 || dstH < 64 {
		workers = 1
	}

	processBand := func(startY, endY int) {
		for dy := startY; dy < endY; dy++ {
			var sy0, wy int
			if dstH > 1 {
				pos := (dy * (srcH - 1) * 256) / (dstH - 1)
				sy0 = pos >> 8
				wy = pos & 255
			}
			sy1 := sy0 + 1
			if sy1 >= srcH {
				sy1 = srcH - 1
			}
			row0 := src[sy0*pitch : sy0*pitch+srcW*4]
			row1 := src[sy1*pitch : sy1*pitch+srcW*4]
			yRow := yPlane[dy*dstW : (dy+1)*dstW]
			evenY := dy%2 == 0
			iwy := 256 - wy

			for dx := 0; dx < dstW; dx++ {
				var sx0, wx int
				if dstW > 1 {
					posX := (dx * (srcW - 1) * 256) / (dstW - 1)
					sx0 = posX >> 8
					wx = posX & 255
				}
				sx1 := sx0 + 1
				if sx1 >= srcW {
					sx1 = srcW - 1
				}
				iwx := 256 - wx

				w00 := iwx * iwy
				w10 := wx * iwy
				w01 := iwx * wy
				w11 := wx * wy

				p00 := sx0 * 4
				p10 := sx1 * 4
				b := (int(row0[p00])*w00 + int(row0[p10])*w10 + int(row1[p00])*w01 + int(row1[p10])*w11 + 32768) >> 16
				g := (int(row0[p00+1])*w00 + int(row0[p10+1])*w10 + int(row1[p00+1])*w01 + int(row1[p10+1])*w11 + 32768) >> 16
				r := (int(row0[p00+2])*w00 + int(row0[p10+2])*w10 + int(row1[p00+2])*w01 + int(row1[p10+2])*w11 + 32768) >> 16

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

	if workers == 1 {
		processBand(0, dstH)
		return
	}
	pairRows := dstH / 2
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		sy := (w * pairRows / workers) * 2
		ey := ((w + 1) * pairRows / workers) * 2
		if w == workers-1 {
			ey = dstH
		}
		if sy >= ey {
			continue
		}
		wg.Add(1)
		go func(s, e int) {
			defer wg.Done()
			processBand(s, e)
		}(sy, ey)
	}
	wg.Wait()
}

func bgraPtrToNV12(srcPtr uintptr, pitch, width, height int, nv12 []byte) {
	yPlane := nv12[:width*height]
	uvPlane := nv12[width*height:]
	src := unsafe.Slice((*byte)(unsafe.Pointer(srcPtr)), pitch*height)

	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers < 1 || height < 64 {
		workers = 1
	}

	processBand := func(startY, endY int) {
		for y := startY; y < endY; y++ {
			row := src[y*pitch : y*pitch+width*4]
			yRow := yPlane[y*width : (y+1)*width]
			evenY := y%2 == 0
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
				if evenY && x%2 == 0 {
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

	if workers == 1 {
		processBand(0, height)
		return
	}
	pairRows := height / 2
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		sy := (w * pairRows / workers) * 2
		ey := ((w + 1) * pairRows / workers) * 2
		if w == workers-1 {
			ey = height
		}
		if sy >= ey {
			continue
		}
		wg.Add(1)
		go func(s, e int) {
			defer wg.Done()
			processBand(s, e)
		}(sy, ey)
	}
	wg.Wait()
}
