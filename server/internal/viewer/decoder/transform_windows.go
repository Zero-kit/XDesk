//go:build windows

package decoder

import (
	"fmt"
	"log"
	"unsafe"

	"golang.org/x/sys/windows"
	"xdesk/server/internal/wincom"
)

var (
	mfplatDLL                = windows.NewLazySystemDLL("mfplat.dll")
	procMFTEnum2             = mfplatDLL.NewProc("MFTEnum2")
	procMFCreateMediaType    = mfplatDLL.NewProc("MFCreateMediaType")
	procMFCreateSample       = mfplatDLL.NewProc("MFCreateSample")
	procMFCreateMemoryBuffer = mfplatDLL.NewProc("MFCreateMemoryBuffer")
)

var (
	clsidCMSH264DecoderMFT = wincom.GUID{Data1: 0x62ce7e72, Data2: 0x4c71, Data3: 0x4d20, Data4: [8]byte{0xb1, 0x5d, 0x45, 0x28, 0x31, 0xa8, 0x7d, 0x9d}}
	mfCategoryVideoDecoder = wincom.GUID{Data1: 0xd6c02d4b, Data2: 0x6833, Data3: 0x45b4, Data4: [8]byte{0x97, 0x1a, 0x05, 0xa4, 0xb0, 0x4b, 0xab, 0x91}}
	iidIMFTransform        = wincom.GUID{Data1: 0xbf94c121, Data2: 0x5b05, Data3: 0x4e6f, Data4: [8]byte{0x80, 0x00, 0xba, 0x59, 0x89, 0x61, 0x41, 0x4d}}
	mfMediaTypeVideo       = wincom.GUID{Data1: 0x73646976, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatH264      = wincom.GUID{Data1: 0x34363248, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatAV1       = wincom.GUID{Data1: 0x31305641, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}} // AV01
	mfVideoFormatHEVC      = wincom.GUID{Data1: 0x43564548, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatNV12      = wincom.GUID{Data1: 0x3231564e, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatAYUV      = wincom.GUID{Data1: 0x56555941, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfMtMajorType          = wincom.GUID{Data1: 0x48eba18e, Data2: 0xf8c9, Data3: 0x4687, Data4: [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	mfMtSubtype            = wincom.GUID{Data1: 0xf7e34c9a, Data2: 0x42e8, Data3: 0x4714, Data4: [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	mfMtDefaultStride      = wincom.GUID{Data1: 0x644b4e48, Data2: 0x1e02, Data3: 0x4516, Data4: [8]byte{0xb0, 0xeb, 0xc0, 0x1c, 0xa9, 0xd4, 0x9a, 0xc6}}
	mfMtFrameSize          = wincom.GUID{Data1: 0x1652c33d, Data2: 0xd6b2, Data3: 0x4012, Data4: [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	mfMtInterlaceMode      = wincom.GUID{Data1: 0xe2724bb8, Data2: 0xe676, Data3: 0x4806, Data4: [8]byte{0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd}}
	mfLowLatency           = wincom.GUID{Data1: 0x9c27891a, Data2: 0xed7a, Data3: 0x40e1, Data4: [8]byte{0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}}
	mfTransformAsync       = wincom.GUID{Data1: 0xf81a699a, Data2: 0x649a, Data3: 0x497d, Data4: [8]byte{0x8c, 0x73, 0x29, 0xf8, 0xfe, 0xd6, 0xad, 0x7a}}
	mfTransformAsyncUnlock = wincom.GUID{Data1: 0xe5666d6b, Data2: 0x3422, Data3: 0x4eb6, Data4: [8]byte{0xa4, 0x21, 0xda, 0x7d, 0xb1, 0xf8, 0xe2, 0x07}}
	iidIMFMediaEventGen    = wincom.GUID{Data1: 0x2cd0bd52, Data2: 0xbcd5, Data3: 0x4b89, Data4: [8]byte{0xb6, 0x2c, 0xea, 0xdc, 0x0c, 0x03, 0x1e, 0x7d}}
	mfSAD3D11Aware         = wincom.GUID{Data1: 0x206b4fc8, Data2: 0xfcf9, Data3: 0x4c51, Data4: [8]byte{0xaf, 0xe3, 0x97, 0x64, 0x36, 0x9e, 0x33, 0xa0}}
	mfMtMinDisplayAperture = wincom.GUID{Data1: 0xd7388766, Data2: 0x18fe, Data3: 0x48c6, Data4: [8]byte{0xa1, 0x77, 0xee, 0x89, 0x48, 0x67, 0xc8, 0xc4}}
	mfMtGeometricAperture  = wincom.GUID{Data1: 0x66758743, Data2: 0x7e5f, Data3: 0x400d, Data4: [8]byte{0x98, 0x0a, 0xaa, 0x85, 0x96, 0xc8, 0x56, 0x96}}
	mfMtYUVMatrix          = wincom.GUID{Data1: 0x3e23d450, Data2: 0x2c75, Data3: 0x4d25, Data4: [8]byte{0xa0, 0x0e, 0xb9, 0x16, 0x70, 0xd1, 0x23, 0x27}}
	mfMtNominalRange       = wincom.GUID{Data1: 0xc21b8ee5, Data2: 0xb956, Data3: 0x4071, Data4: [8]byte{0x8d, 0xaf, 0x32, 0x5e, 0xdf, 0x5c, 0xab, 0x11}}
	codecAPILowLatencyMode = wincom.GUID{Data1: 0x9c27891a, Data2: 0xed7a, Data3: 0x40e1, Data4: [8]byte{0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}}
)

type mftRegisterTypeInfo struct {
	GuidMajorType wincom.GUID
	GuidSubtype   wincom.GUID
}

type mftOutputStreamInfo struct {
	DwFlags     uint32
	CbSize      uint32
	CbAlignment uint32
}

// Transform owns a decoder and its event generator on the render thread.
// The caller retains the DXGI manager and all presentation resources.
type Transform struct {
	mft, events      *wincom.Object
	eventShutdown    *wincom.Object
	eventCallback    *mftEventCallback
	info             mftOutputStreamInfo
	chroma444, hdr10 bool
}

type TransformConfig struct {
	Codec                         string
	Width, Height                 int
	Chroma444, HDR10, HardwareAV1 bool
	DXGIManager                   *wincom.Object
}

func CanEnumerateTransforms() bool { return procMFTEnum2.Find() == nil }

func OpenTransform(cfg TransformConfig) (*Transform, error) {
	if cfg.HDR10 && (cfg.Codec != "H.265" || cfg.Chroma444 || cfg.DXGIManager == nil) {
		return nil, fmt.Errorf("HDR10 requires HEVC Main10 4:2:0 and a D3D11 device manager")
	}
	d := &Transform{chroma444: cfg.Chroma444, hdr10: cfg.HDR10}
	configure := func(mft *wincom.Object) error { return d.configure(mft, cfg) }
	if cfg.Codec == "H.264" {
		if mft, err := wincom.CreateInProc("CoCreateInstance(CMSH264DecoderMFT)", &clsidCMSH264DecoderMFT, &iidIMFTransform); err == nil {
			if err := configure(mft); err != nil {
				return nil, err
			}
			return d, nil
		}
	}
	if err := enumerateVideoDecoderMFT(cfg.Codec, cfg.HDR10, configure); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Transform) Async() bool { return d != nil && d.events != nil }

func (d *Transform) Close() {
	if d == nil {
		return
	}
	if d.eventCallback != nil {
		d.eventCallback.stop()
		d.eventCallback = nil
	}
	if d.eventShutdown != nil {
		_ = d.eventShutdown.Invoke("IMFShutdown::Shutdown", 3)
		d.eventShutdown.Release()
		d.eventShutdown = nil
	}
	d.events.Release()
	d.mft.Release()
	d.events, d.mft = nil, nil
}

// Takes ownership of mft, including when its output format is unsuitable.
func (d *Transform) configure(mft *wincom.Object, cfg TransformConfig) (err error) {
	codec, want444, hdr10 := cfg.Codec, cfg.Chroma444, cfg.HDR10
	var evGen *wincom.Object
	defer func() {
		if err != nil {
			evGen.Release()
			mft.Release()
		}
	}()
	isAsync := false
	d3dSet := false
	if attr, err := mft.GetObject("GetAttributes", 8); err == nil {
		var asyncFlag uint32
		if int32(attr.Call(7, unsafe.Pointer(&mfTransformAsync), unsafe.Pointer(&asyncFlag))) >= 0 && asyncFlag != 0 {
			isAsync = true
			attr.Call(21, unsafe.Pointer(&mfTransformAsyncUnlock), 1)
		}
		attr.Call(21, unsafe.Pointer(&mfLowLatency), 1)
		attr.Call(21, unsafe.Pointer(&codecAPILowLatencyMode), 1)
		var aware uint32
		if cfg.DXGIManager != nil && int32(attr.Call(7, unsafe.Pointer(&mfSAD3D11Aware), unsafe.Pointer(&aware))) >= 0 && aware != 0 {
			if mft.Invoke("MFT_MESSAGE_SET_D3D_MANAGER", 23, 2, cfg.DXGIManager) == nil {
				d3dSet = true
			}
		}
		attr.Release()
	}
	if codec == "AV1" && cfg.HardwareAV1 && !d3dSet {
		return fmt.Errorf("automatic AV1 requires a D3D11 decoder")
	}
	if hdr10 && !d3dSet {
		return fmt.Errorf("HEVC decoder does not accept D3D11 output")
	}

	if isAsync {
		evGen, err = mft.QueryInterface(&iidIMFMediaEventGen)
		if err != nil {
			return fmt.Errorf("async MFT missing IMFMediaEventGenerator: %w", err)
		}
	}

	inType, err := makeMFVideoType(codec, hdr10, cfg.Width, cfg.Height)
	if err != nil {
		return err
	}
	err = mft.Invoke("SetInputType", 15, 0, inType, 0)
	inType.Release()
	if err != nil {
		return err
	}

	if err := selectDecoderOutput(mft, want444, hdr10); err != nil {
		return err
	}
	_ = mft.Invoke("BeginStreaming", 23, 0x10000000, 0)
	_ = mft.Invoke("StartOfStream", 23, 0x10000003, 0)
	if err := d.getMFTOutputInfo(mft, hdr10); err != nil {
		return err
	}
	d.mft, d.events = mft, evGen
	d.enableEventWake()
	log.Printf("[viewer/win] MFT ready (codec=%s, chroma444=%v, hdr10=%v, async=%v, d3d11=%v, outFlags=0x%x)", codec, want444, hdr10, isAsync, d3dSet, d.info.DwFlags)
	return nil
}

// MFT_OUTPUT_STREAM_PROVIDES_SAMPLES or CAN_PROVIDE_SAMPLES is required
// for DXVA textures. Never allocate an 8-bit system buffer for Main10.
func (d *Transform) getMFTOutputInfo(mft *wincom.Object, hdr10 bool) error {
	d.info = mftOutputStreamInfo{}
	if err := mft.Invoke("GetOutputStreamInfo", 7, 0, unsafe.Pointer(&d.info)); err != nil {
		return err
	}
	if hdr10 && d.info.DwFlags&0x300 == 0 {
		return fmt.Errorf("HEVC Main10 decoder requires system-memory output")
	}
	return nil
}

func mfVideoSubtype(codec string) wincom.GUID {
	switch codec {
	case "AV1":
		return mfVideoFormatAV1
	case "H.265":
		return mfVideoFormatHEVC
	}
	return mfVideoFormatH264
}

func enumerateVideoDecoderMFT(codec string, hdr10 bool, configure func(*wincom.Object) error) error {
	subtype := mfVideoSubtype(codec)
	in := mftRegisterTypeInfo{mfMediaTypeVideo, subtype}
	outputFilter := &mftRegisterTypeInfo{mfMediaTypeVideo, mfVideoFormatNV12}
	// Prefer synchronous MFTs first; fall back to async/hardware MFTs (e.g. HEVC Video Extension).
	flagOrder := []uint32{
		1 | 4 | 0x40,     // SYNCMFT | HARDWARE | SORTANDFILTER
		1 | 2 | 4 | 0x40, // SYNCMFT | ASYNCMFT | HARDWARE | SORTANDFILTER
	}
	if hdr10 {
		// Some extensions register NV12 only, then expose P010 once the
		// input profile is Main10. Validate each transform on the real GPU.
		outputFilter = nil
		flagOrder = flagOrder[1:]
	}
	var lastErr error
	for _, flags := range flagOrder {
		var list **wincom.Object
		var n uint32
		hr, _, _ := procMFTEnum2.Call(
			uintptr(unsafe.Pointer(&mfCategoryVideoDecoder)),
			uintptr(flags),
			uintptr(unsafe.Pointer(&in)),
			uintptr(unsafe.Pointer(outputFilter)),
			0,
			uintptr(unsafe.Pointer(&list)),
			uintptr(unsafe.Pointer(&n)),
		)
		if err := wincom.CheckHR("MFTEnum2(decoder)", hr); err != nil {
			lastErr = err
			continue
		}
		if list != nil {
			cands := unsafe.Slice(list, n)
			configured := false
			for _, a := range cands {
				if !configured {
					if mft, err := a.GetObject("ActivateObject", 33, unsafe.Pointer(&iidIMFTransform)); err == nil {
						lastErr = configure(mft)
						configured = lastErr == nil
					} else {
						lastErr = err
					}
				}
				a.Release()
			}
			wincom.Free(unsafe.Pointer(list))
			if configured {
				return nil
			}
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("no MediaFoundation decoder MFT found (codec=%s)", codec)
}

func makeMFVideoType(codec string, hdr10 bool, width, height int) (*wincom.Object, error) {
	var mt *wincom.Object
	hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt)))
	if err := wincom.CheckHR("MFCreateMediaType", hr); err != nil {
		return nil, err
	}
	subtype := mfVideoSubtype(codec)
	mt.Call(24, unsafe.Pointer(&mfMtMajorType), unsafe.Pointer(&mfMediaTypeVideo))
	mt.Call(24, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&subtype))
	mt.Call(22, unsafe.Pointer(&mfMtFrameSize), uint64(width)<<32|uint64(height)) // Initial hint; decoder updates via STREAM_CHANGE
	mt.Call(21, unsafe.Pointer(&mfMtInterlaceMode), 2)                            // Progressive
	if hdr10 {
		for _, a := range hdr10DecoderAttributes {
			if err := mt.Invoke("SetUINT32(Main10)", 21, unsafe.Pointer(a.id), a.value); err != nil {
				mt.Release()
				return nil, err
			}
		}
	}
	return mt, nil
}

var (
	mfVideoFormatP010    = wincom.GUID{Data1: 0x30313050, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfMtMpeg2Profile     = wincom.GUID{Data1: 0xad76a80b, Data2: 0x2d5c, Data3: 0x4e0b, Data4: [8]byte{0xb3, 0x75, 0x64, 0xe5, 0x20, 0x13, 0x70, 0x36}}
	mfMtTransferFunction = wincom.GUID{Data1: 0x5fb0fce9, Data2: 0xbe5c, Data3: 0x4935, Data4: [8]byte{0xa8, 0x11, 0xec, 0x83, 0x8f, 0x8e, 0xed, 0x93}}
	mfMtVideoPrimaries   = wincom.GUID{Data1: 0xdbfbe4d7, Data2: 0x0740, Data3: 0x4ee0, Data4: [8]byte{0x81, 0x92, 0x85, 0x0a, 0xb0, 0xe2, 0x19, 0x35}}
	// MF video enums use different values from HEVC VUI code points.
	hdr10DecoderAttributes = [...]struct {
		id    *wincom.GUID
		value uint32
	}{
		{&mfMtMpeg2Profile, 2},      // eAVEncH265VProfile_Main_420_10
		{&mfMtTransferFunction, 15}, // MFVideoTransFunc_2084
		{&mfMtVideoPrimaries, 9},    // MFVideoPrimaries_BT2020
		{&mfMtYUVMatrix, 4},         // MFVideoTransferMatrix_BT2020_10
		{&mfMtNominalRange, 2},      // MFNominalRange_16_235
	}
)

func selectDecoderOutput(mft *wincom.Object, want444, hdr10 bool) error {
	var nv12Fallback *wincom.Object
	for i := uint32(0); i < 32; i++ {
		mt, err := mft.GetObject("GetOutputAvailableType", 14, uint32(0), i)
		if err != nil {
			break
		}
		var sub wincom.GUID
		hr := mt.Call(10, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&sub)) // GetGUID = slot 10
		if int32(hr) >= 0 {
			if hdr10 {
				if sub == mfVideoFormatP010 {
					err := mft.Invoke("SetOutputType(P010)", 16, uint32(0), mt, uint32(0))
					mt.Release()
					return err
				}
				mt.Release()
				continue
			}
			if want444 && sub == mfVideoFormatAYUV {
				if err := mft.Invoke("SetOutputType(AYUV)", 16, uint32(0), mt, uint32(0)); err == nil {
					mt.Release()
					if nv12Fallback != nil {
						nv12Fallback.Release()
					}
					return nil
				}
			}
			if sub == mfVideoFormatNV12 && nv12Fallback == nil {
				nv12Fallback = mt
				if !want444 {
					break
				}
				continue
			}
		}
		mt.Release()
	}
	if hdr10 {
		return fmt.Errorf("HEVC Main10 decoder does not expose P010 output")
	}
	if nv12Fallback != nil {
		err := mft.Invoke("SetOutputType(NV12)", 16, uint32(0), nv12Fallback, uint32(0))
		nv12Fallback.Release()
		return err
	}
	return fmt.Errorf("decoder MFT does not expose AYUV or NV12 output")
}

type OutputFormat struct {
	CodedW, CodedH, VisibleW, VisibleH uint32
	NV12                               bool
	Stride                             int32
	ColorMode                          float32
}

// OutputFormat retains the previous aperture when a stream change does not
// include replacement dimensions. A missing subtype disables software upload.
func (d *Transform) OutputFormat(prev OutputFormat) OutputFormat {
	prev.NV12, prev.Stride = false, 0
	mt, err := d.mft.GetObject("GetOutputCurrentType", 18, uint32(0))
	if err != nil {
		return prev
	}
	defer mt.Release()

	var subtype wincom.GUID
	prev.NV12 = int32(mt.Call(10, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&subtype))) >= 0 && subtype == mfVideoFormatNV12
	var stride uint32
	if int32(mt.Call(7, unsafe.Pointer(&mfMtDefaultStride), unsafe.Pointer(&stride))) >= 0 {
		prev.Stride = int32(stride)
	}

	var packed uint64
	if int32(mt.Call(8, unsafe.Pointer(&mfMtFrameSize), unsafe.Pointer(&packed))) >= 0 && packed != 0 {
		w := uint32(packed >> 32)
		h := uint32(packed & 0xffffffff)
		if w > 0 && h > 0 {
			prev.CodedW, prev.CodedH = w, h
			prev.VisibleW, prev.VisibleH = w, h
		}
	}
	// Prefer the minimum display aperture to the geometric aperture so
	// padded DXVA surfaces don't introduce a bottom/right border.
	for _, id := range []*wincom.GUID{&mfMtMinDisplayAperture, &mfMtGeometricAperture} {
		var area [4]int32 // MFVideoArea: OffsetX, OffsetY, cx, cy
		var cb uint32
		if int32(mt.Call(15, unsafe.Pointer(id), unsafe.Pointer(&area[0]), uint32(16), unsafe.Pointer(&cb))) >= 0 && cb == 16 &&
			area[2] > 0 && area[3] > 0 && uint32(area[2]) <= prev.CodedW && uint32(area[3]) <= prev.CodedH {
			prev.VisibleW, prev.VisibleH = uint32(area[2]), uint32(area[3])
			break
		}
	}
	// Detect YUV transfer matrix (BT.709=1, BT.601=2) and nominal range (Full=1, Video=2).
	var matrix, nomRange uint32
	isBT601 := int32(mt.Call(7, unsafe.Pointer(&mfMtYUVMatrix), unsafe.Pointer(&matrix))) >= 0 && matrix == 2
	isFull := int32(mt.Call(7, unsafe.Pointer(&mfMtNominalRange), unsafe.Pointer(&nomRange))) >= 0 && nomRange == 1
	cm := float32(0)
	if isBT601 {
		cm += 1
	}
	if isFull {
		cm += 2
	}
	prev.ColorMode = cm
	return prev
}
