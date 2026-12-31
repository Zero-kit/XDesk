//go:build windows

package capture

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/hostagent/retry"
	"xdesk/server/internal/hostagent/winservice"
	"xdesk/server/internal/product"
	"xdesk/server/internal/wincom"
)

var (
	d3d11DLL  = syscall.NewLazyDLL("d3d11.dll")
	mfplatDLL = syscall.NewLazyDLL("mfplat.dll")
	dxgiDLL   = syscall.NewLazyDLL("dxgi.dll")

	procD3D11CreateDevice    = d3d11DLL.NewProc("D3D11CreateDevice")
	procMFStartup            = mfplatDLL.NewProc("MFStartup")
	procMFShutdown           = mfplatDLL.NewProc("MFShutdown")
	procMFTEnum2             = mfplatDLL.NewProc("MFTEnum2")
	procMFCreateMediaType    = mfplatDLL.NewProc("MFCreateMediaType")
	procMFCreateSample       = mfplatDLL.NewProc("MFCreateSample")
	procMFCreateMemoryBuffer = mfplatDLL.NewProc("MFCreateMemoryBuffer")

	procFactory    = dxgiDLL.NewProc("CreateDXGIFactory1")
	procAttributes = mfplatDLL.NewProc("MFCreateAttributes")
	procManager    = mfplatDLL.NewProc("MFCreateDXGIDeviceManager")
	procAllocator  = mfplatDLL.NewProc("MFCreateVideoSampleAllocatorEx")
)

var (
	iidIDXGIOutput1                 = windows.GUID{Data1: 0x00cddea8, Data2: 0x939b, Data3: 0x4b83, Data4: [8]byte{0xa3, 0x40, 0xa6, 0x85, 0x22, 0x66, 0x66, 0xcc}}
	iidID3D11Texture2D              = windows.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
	iidIMFTransform                 = windows.GUID{Data1: 0xbf94c121, Data2: 0x5b05, Data3: 0x4e6f, Data4: [8]byte{0x80, 0x00, 0xba, 0x59, 0x89, 0x61, 0x41, 0x4d}}
	iidICodecAPI                    = windows.GUID{Data1: 0x901db4c7, Data2: 0x31ce, Data3: 0x41a2, Data4: [8]byte{0x85, 0xdc, 0x8f, 0xa0, 0xbf, 0x41, 0xb8, 0xda}}
	mfCategoryVideoEncoder          = windows.GUID{Data1: 0xf79eac7d, Data2: 0xe545, Data3: 0x4387, Data4: [8]byte{0xbd, 0xee, 0xd6, 0x47, 0xd7, 0xbd, 0xe4, 0x2a}}
	mfMediaTypeVideo                = windows.GUID{Data1: 0x73646976, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatH264               = windows.GUID{Data1: 0x34363248, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatNV12               = windows.GUID{Data1: 0x3231564e, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfMtMajorType                   = windows.GUID{Data1: 0x48eba18e, Data2: 0xf8c9, Data3: 0x4687, Data4: [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	mfMtSubtype                     = windows.GUID{Data1: 0xf7e34c9a, Data2: 0x42e8, Data3: 0x4714, Data4: [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	mfMtAvgBitrate                  = windows.GUID{Data1: 0x20332624, Data2: 0xfb0d, Data3: 0x4d9e, Data4: [8]byte{0xbd, 0x0d, 0xcb, 0xf6, 0x78, 0x6c, 0x10, 0x2e}}
	mfMtInterlaceMode               = windows.GUID{Data1: 0xe2724bb8, Data2: 0xe676, Data3: 0x4806, Data4: [8]byte{0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd}}
	mfMtFrameSize                   = windows.GUID{Data1: 0x1652c33d, Data2: 0xd6b2, Data3: 0x4012, Data4: [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	mfMtFrameRate                   = windows.GUID{Data1: 0xc459a2e8, Data2: 0x3d2c, Data3: 0x4e44, Data4: [8]byte{0xb1, 0x32, 0xfe, 0xe5, 0x15, 0x6c, 0x7b, 0xb0}}
	mfMtPixelAspectRatio            = windows.GUID{Data1: 0xc6376a1e, Data2: 0x8d0a, Data3: 0x4027, Data4: [8]byte{0xbe, 0x45, 0x6d, 0x9a, 0x0a, 0xd3, 0x9b, 0xb6}}
	mfMtMpeg2Profile                = windows.GUID{Data1: 0xad76a80b, Data2: 0x2d5c, Data3: 0x4e0b, Data4: [8]byte{0xb3, 0x75, 0x64, 0xe5, 0x20, 0x13, 0x70, 0x36}}
	mfLowLatency                    = windows.GUID{Data1: 0x9c27891a, Data2: 0xed7a, Data3: 0x40e1, Data4: [8]byte{0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}}
	codecApiAVEncMPVDefaultBP       = windows.GUID{Data1: 0x8d390aac, Data2: 0xdc5c, Data3: 0x4200, Data4: [8]byte{0xb5, 0x7f, 0x81, 0x4d, 0x04, 0xba, 0xba, 0xb2}}
	codecApiAVEncMPVGOPSize         = windows.GUID{Data1: 0x95f31b26, Data2: 0x95a4, Data3: 0x41aa, Data4: [8]byte{0x93, 0x03, 0x24, 0x6a, 0x7f, 0xc6, 0xee, 0xf1}}
	codecApiAVEncVideoForceKeyFrame = windows.GUID{Data1: 0x398c1b98, Data2: 0x8353, Data3: 0x475a, Data4: [8]byte{0x9e, 0xf2, 0x8f, 0x26, 0x5d, 0x26, 0x03, 0x45}}
	mfRateControlMode               = windows.GUID{Data1: 0x1c0608e9, Data2: 0x370c, Data3: 0x4710, Data4: [8]byte{0x8a, 0x58, 0xcb, 0x61, 0x81, 0xc4, 0x24, 0x23}}
	codecApiAVEncCommonMeanBitRate  = windows.GUID{Data1: 0xf7222374, Data2: 0x2144, Data3: 0x4815, Data4: [8]byte{0xb5, 0x50, 0xa3, 0x7f, 0x8e, 0x12, 0xee, 0x52}}
	codecApiAVEncCommonMaxBitRate   = windows.GUID{Data1: 0x9651eae4, Data2: 0x39b9, Data3: 0x4ebf, Data4: [8]byte{0x85, 0xef, 0xd7, 0xf4, 0x44, 0xec, 0x74, 0x65}}
	iidFactory                      = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	iidVideoDevice                  = windows.GUID{Data1: 0x10ec4d5b, Data2: 0x975a, Data3: 0x4689, Data4: [8]byte{0xb9, 0xe4, 0xd0, 0xaa, 0xc3, 0x0f, 0xe3, 0x33}}
	iidVideoContext                 = windows.GUID{Data1: 0x61f21c45, Data2: 0x3c0e, Data3: 0x4a74, Data4: [8]byte{0x9c, 0xea, 0x67, 0x10, 0x0d, 0x9a, 0xd5, 0xe4}}
	iidMultithread                  = windows.GUID{Data1: 0x9b7e4e00, Data2: 0x342c, Data3: 0x4106, Data4: [8]byte{0xa1, 0x9f, 0x4f, 0x27, 0x04, 0xf6, 0x89, 0xf0}}
	iidEvents                       = windows.GUID{Data1: 0x2cd0bd52, Data2: 0xbcd5, Data3: 0x4b89, Data4: [8]byte{0xb6, 0x2c, 0xea, 0xdc, 0x0c, 0x03, 0x1e, 0x7d}}
	iidAllocator                    = windows.GUID{Data1: 0x545b3a48, Data2: 0x3283, Data3: 0x4f62, Data4: [8]byte{0x86, 0x6f, 0xa6, 0x2d, 0x8f, 0x59, 0x8f, 0x9f}}
	iidDXGIBuffer                   = windows.GUID{Data1: 0xe7174cfa, Data2: 0x1c9e, Data3: 0x48b1, Data4: [8]byte{0x88, 0x66, 0x62, 0x62, 0x26, 0xbf, 0xc2, 0x58}}
	mfAdapter                       = windows.GUID{Data1: 0x1d39518c, Data2: 0xe220, Data3: 0x4da8, Data4: [8]byte{0xa0, 0x7f, 0xba, 0x17, 0x25, 0x52, 0xd6, 0xb1}}
	mfUnlock                        = windows.GUID{Data1: 0xe5666d6b, Data2: 0x3422, Data3: 0x4eb6, Data4: [8]byte{0xa4, 0x21, 0xda, 0x7d, 0xb1, 0xf8, 0xe2, 0x07}}
	mfAware                         = windows.GUID{Data1: 0x206b4fc8, Data2: 0xfcf9, Data3: 0x4c51, Data4: [8]byte{0xaf, 0xe3, 0x97, 0x64, 0x36, 0x9e, 0x33, 0xa0}}
	mfBindFlags                     = windows.GUID{Data1: 0xeacf97ad, Data2: 0x065c, Data3: 0x4408, Data4: [8]byte{0xbe, 0xe3, 0xfd, 0xcb, 0xfd, 0x12, 0x8b, 0xe2}}
	mfVideoFormatHEVC               = windows.GUID{Data1: 0x43564548, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
)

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
	GuidMajorType windows.GUID
	GuidSubtype   windows.GUID
}

type mftOutputDataBuffer struct {
	DwStreamID uint32
	PSample    *wincom.Object
	DwStatus   uint32
	PEvents    *wincom.Object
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

func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, _ SampleWriter, display uint32, fps int, bitrateKbps int) {
	c := OptionsFrom(ctx)
	c.Display = display
	StartScreenCapture(context.WithValue(ctx, captureControlKey{}, c), track, fps, bitrateKbps)
}

func isDesktopSwitchError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "0x887a0026") || // DXGI_ERROR_ACCESS_LOST
		strings.Contains(s, "0x80070005") || // E_ACCESSDENIED (UAC / Winlogon secure desktop)
		strings.Contains(s, "0x887a0004") || // DXGI_ERROR_UNSUPPORTED (transient during desktop switch)
		strings.Contains(s, "0x80004005") || // E_FAIL (transient DuplicateOutput during UAC transition)
		strings.Contains(s, "0x887a0005") || // DXGI_ERROR_DEVICE_REMOVED
		strings.Contains(s, "0x887a0007") || // DXGI_ERROR_DEVICE_RESET
		strings.Contains(s, "access_lost") ||
		strings.Contains(s, "access denied") ||
		strings.Contains(s, "duplicateoutput") ||
		strings.Contains(s, "no longer attached")
}

func isNativeGPUUnsupported(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "0x80070057") || // E_INVALIDARG (AMD CreateVideoProcessorInputView)
		strings.Contains(s, "does not match preferred vendor") ||
		strings.Contains(s, "no h.264 hardware mft") ||
		strings.Contains(s, "lacks d3d11 surface input")
}

func StartScreenCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	if d, ok := ctx.Value(desktopKey{}).(Desktop); !ok || d.Transitioning == nil || d.Resolve == nil {
		log.Print("[capture] missing desktop inventory")
		return
	}
	if fps <= 0 {
		fps = 60
	}
	if fps > 144 {
		fps = 144
	}
	if bitrateKbps <= 0 {
		bitrateKbps = product.CaptureBitrateKbps
	}

	ctrl := OptionsFrom(ctx)
	only := NativeWindows(ctrl.Encoder)
	// An AV1 capture must bypass the AVC/HEVC-only shared pool. Do not let an
	// existing AVC/HEVC MFT session override the requested codec.
	if ctrl.AV1 {
		if mediaD3DEnabled(ctrl) {
			if err := runNativeGPU(ctx, track, fps, ctrl.OpenBitrate(bitrateKbps)); err == nil || ctx.Err() != nil {
				return
			} else {
				log.Printf("[capture] D3D11 AV1 fallback: %v", err)
			}
		}
		if !only {
			tryWindowsVirtualCapture(ctx, track, fps, ctrl.OpenBitrate(bitrateKbps))
			for ctx.Err() == nil {
				err := runWindowsFFmpegHardware(ctx, track, fps, ctrl.OpenBitrate(bitrateKbps))
				if ctx.Err() != nil {
					return
				}
				if err == errOutputChanged || err != nil && strings.Contains(err.Error(), "video stream ended") {
					select {
					case <-ctx.Done():
						return
					case <-time.After(150 * time.Millisecond):
						continue
					}
				}
				log.Printf("[capture] AV1 unavailable: %v", err)
				break
			}
		}
		if _, locked := track.(fixedCodecWriter); locked {
			return
		}
		ctrl.AV1 = false
		ctx = context.WithValue(ctx, captureControlKey{}, ctrl)
	}
	startNative := func(ctx context.Context) error {
		kbps := ctrl.OpenBitrate(bitrateKbps)
		if pool, _ := ctx.Value(poolKey{}).(*Pool); pool != nil {
			// A pool group outlives individual peers and has a fresh context.
			desktopBinding := desktop(ctx)
			return pool.Stream(ctx, track, fps, kbps, func(child context.Context, w SampleWriter, fps, kbps int) error {
				return runNativeGPU(WithDesktop(child, desktopBinding), w, fps, kbps)
			})
		}
		return runNativeGPU(ctx, track, fps, kbps)
	}
	if ctrl.HDR10 {
		if !ctrl.RemoteCursor && !ctrl.Chroma444 {
			err := startNative(ctx)
			if ctx.Err() != nil {
				return
			}
			log.Printf("[capture] HDR10 unavailable, reverting to SDR: %v", err)
		}
		// No implicit conversion via swscale. Several versions clip all
		// scRGB highlights above 80 nits while converting packed FP16.
		ctrl.HDR10 = false
		ctx = context.WithValue(ctx, captureControlKey{}, ctrl)
	}
	// Only the capture-local copy may be downgraded. The peer still needs
	// the original request to compare it with the actual 4:2:0 pipeline.
	ctx, preferFFmpeg := windowsSDRRoute(ctx, only)
	ctrl = OptionsFrom(ctx)
	hadNativeSuccess := false
	nativeDisabled := false
	nativeFailures := 0
	for ctx.Err() == nil {
		if !only {
			tryWindowsVirtualCapture(ctx, track, fps, ctrl.OpenBitrate(bitrateKbps))
			if ctx.Err() != nil {
				return
			}
		}
		if !nativeDisabled && !preferFFmpeg {
			var firstFrame atomic.Pointer[time.Time]
			nativeCtx := context.WithValue(ctx, captureCallbackKey{}, func(state State) {
				if firstFrame.Load() == nil {
					now := time.Now()
					firstFrame.CompareAndSwap(nil, &now)
				}
				Notify(ctx, state)
			})
			nativeErr := startNative(nativeCtx)
			if ctx.Err() != nil {
				return
			}
			if first := firstFrame.Load(); first != nil {
				hadNativeSuccess = true
				if time.Since(*first) > 2*time.Second {
					nativeFailures = 0
				}
			}
			nativeFailures++
			log.Printf("[capture] native GPU stopped: %v", nativeErr)
			shouldRetry := !isNativeGPUUnsupported(nativeErr) && (isDesktopSwitchError(nativeErr) || (hadNativeSuccess && nativeErr != nil))
			if retryNativeGPU(nativeErr, nativeFailures, shouldRetry) {
				retryDelay := 400 * time.Millisecond
				if winservice.WorkerMode() {
					retryDelay = 150 * time.Millisecond
				}
				if !retry.Wait(ctx, retryDelay) {
					return
				}
				continue
			}
			nativeDisabled = true
		}

		if only {
			return
		}
		log.Print("[capture] trying FFmpeg GPU encoders")
		ffErr := runWindowsFFmpegHardware(ctx, track, fps, ctrl.OpenBitrate(bitrateKbps))
		if ctx.Err() != nil {
			return
		}
		// A slow encoder probe is not proof of a working stream. The CLI
		// reader reports "video stream ended" only after its first sample.
		if isDesktopSwitchError(ffErr) || ffErr == errOutputChanged || ffErr != nil && strings.Contains(ffErr.Error(), "video stream ended") {
			retryDelay := 400 * time.Millisecond
			if winservice.WorkerMode() {
				retryDelay = 150 * time.Millisecond
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(retryDelay):
				continue
			}
		}
		if preferFFmpeg {
			log.Printf("[capture] FFmpeg unavailable for remote cursor or 4:4:4, retrying native 4:2:0: %v", ffErr)
			only = true
			ctx, preferFFmpeg = windowsSDRRoute(ctx, only)
			ctrl = OptionsFrom(ctx)
			continue
		}
		log.Printf("[capture] no GPU pipeline available: %v", ffErr)
		return
	}
}

func buildVideoMediaType(subtype windows.GUID, width, height, fps, bitrateKbps int, profile uint32) (*wincom.Object, error) {
	var mt *wincom.Object
	if hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt))); int32(hr) < 0 || mt == nil {
		return nil, fmt.Errorf("MFCreateMediaType hr=0x%08x", uint32(hr))
	}
	// IMFAttributes::SetGUID = 24, SetUINT32 = 21, SetUINT64 = 22
	mt.Call(24, unsafe.Pointer(&mfMtMajorType), unsafe.Pointer(&mfMediaTypeVideo))
	mt.Call(24, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&subtype))
	mt.Call(21, unsafe.Pointer(&mfMtInterlaceMode), 2) // MFVideoInterlace_Progressive
	frameSize := (uint64(uint32(width)) << 32) | uint64(uint32(height))
	mt.Call(22, unsafe.Pointer(&mfMtFrameSize), frameSize)
	frameRate := (uint64(uint32(fps)) << 32) | 1
	mt.Call(22, unsafe.Pointer(&mfMtFrameRate), frameRate)
	par := (uint64(1) << 32) | 1
	mt.Call(22, unsafe.Pointer(&mfMtPixelAspectRatio), par)
	if bitrateKbps > 0 {
		mt.Call(21, unsafe.Pointer(&mfMtAvgBitrate), bitrateKbps*1000)
	}
	if profile > 0 {
		mt.Call(21, unsafe.Pointer(&mfMtMpeg2Profile), profile)
	}
	return mt, nil
}
