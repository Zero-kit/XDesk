//go:build windows

package viewer

import (
	"fmt"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/decoder"
	"xdesk/server/internal/winvideo"
)

type mftRegisterTypeInfo struct {
	GuidMajorType guid
	GuidSubtype   guid
}

type mftOutputStreamInfo struct {
	DwFlags     uint32
	CbSize      uint32
	CbAlignment uint32
}

type mftOutputDataBuffer struct {
	DwStreamID uint32
	PSample    *comObj
	DwStatus   uint32
	PEvents    *comObj
}

type winRenderer struct {
	winHDRRenderer
	hwnd uintptr
	sess *Session

	queue    decoder.Queue[*attempt]
	stopCh   chan struct{}
	doneCh   chan struct{}
	stopOnce sync.Once

	screenshots chan chan winScreenshot
	resizeWake  chan struct{}
	resizeMu    sync.Mutex
	wantW       uint32
	wantH       uint32
	resized     bool

	rotation atomic.Int32
	videoW   atomic.Int32
	videoH   atomic.Int32

	// D3D11 resources (owned by render goroutine)
	gpuLost      bool
	dev          *comObj
	dc           *comObj
	swapChain    *comObj
	rtv          *comObj
	dxgiMgr      *comObj
	vs           *comObj
	ps           *comObj
	psAYUV       *comObj
	sampler      *comObj
	pointSampler *comObj
	cbuf         *comObj

	nv12Tex *comObj
	srvY    *comObj
	srvUV   *comObj
	nv12W   uint32
	nv12H   uint32

	ayuvTex *comObj
	srvAYUV *comObj
	ayuvW   uint32
	ayuvH   uint32
	useAYUV bool

	swTexY   *comObj
	swTexUV  *comObj
	swSrvY   *comObj
	swSrvUV  *comObj
	swW      uint32
	swH      uint32
	useSW    bool
	swNV12   bool
	swStride int32
	swCopy   []byte

	codedW    uint32
	codedH    uint32
	visW      uint32
	visH      uint32
	swapW     uint32
	swapH     uint32
	colorMode float32

	// Media Foundation decoder (owned by render goroutine)
	mft               *comObj
	mftEventGen       *comObj
	mftOwner          *attempt
	mftCodec          string
	mftIsAsync        bool
	probeHardwareAV1  bool
	mftChroma444      bool
	mftHDR10          bool
	mftOutputFailed   bool
	asyncNeedInput    int
	asyncPollUntil    time.Time
	mftOutInfo        mftOutputStreamInfo
	awaitingIDR       bool
	framePTS          int64
	presentedCount    uint64
	decodeErrCount    uint64
	fedWithoutPresent int
}

func newWinRenderer(hwnd uintptr, sess *Session, initW, initH uint32) *winRenderer {
	if initW == 0 {
		initW = 1280
	}
	if initH == 0 {
		initH = 800
	}
	r := &winRenderer{
		hwnd:        hwnd,
		sess:        sess,
		queue:       decoder.New[*attempt](3),
		stopCh:      make(chan struct{}),
		resizeWake:  make(chan struct{}, 1),
		screenshots: make(chan chan winScreenshot, 1),
		doneCh:      make(chan struct{}),
		wantW:       initW,
		wantH:       initH,
		awaitingIDR: true,
	}
	go r.run()
	return r
}

func (r *winRenderer) enqueue(data []byte, codec string, hdr10 bool) {
	if len(data) == 0 {
		return
	}
	select {
	case <-r.stopCh:
		return
	default:
		r.sess.enqueueVideo(&r.queue, data, codec, hdr10)
	}
}

func (r *winRenderer) setSize(w, h uint32) {
	if w == 0 || h == 0 {
		return
	}
	r.resizeMu.Lock()
	r.wantW = w
	r.wantH = h
	r.resized = true
	r.resizeMu.Unlock()
	r.wakeRender()
}

func (r *winRenderer) wakeRender() {
	select {
	case r.resizeWake <- struct{}{}:
	default:
	}
}

func (r *winRenderer) setRotation(deg int) {
	norm := ((deg % 360) + 360) % 360
	if norm != 90 && norm != 180 && norm != 270 {
		norm = 0
	}
	r.rotation.Store(int32(norm))
}

func (r *winRenderer) stop() {
	r.stopOnce.Do(func() {
		close(r.stopCh)
	})
	<-r.doneCh
}

func (r *winRenderer) run() {
	defer close(r.doneCh)
	if unsafe.Sizeof(uintptr(0)) != 8 {
		log.Printf("[viewer/win] 64-bit Windows required")
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if err := checkHR("CoInitializeEx", hr); err != nil {
		log.Printf("[viewer/win] %v", err)
		return
	}
	defer procCoUninitialize.Call()

	hr, _, _ = procMFStartup.Call(0x00020070, 0)
	if err := checkHR("MFStartup", hr); err != nil {
		log.Printf("[viewer/win] %v", err)
		return
	}
	defer procMFShutdown.Call()

	defer r.releaseAll()
	if err := r.initD3D11(); err != nil {
		log.Printf("[viewer/win] D3D11 init failed: %v", err)
		return
	}

	r.clearBlack()

	asyncTimer := time.NewTimer(time.Hour)
	asyncTimer.Stop()
	defer asyncTimer.Stop()
	var asyncWake <-chan time.Time

	for {
		if r.gpuLost && !r.recoverVideoDevice() {
			return
		}
		pollAsync := r.mftIsAsync && time.Now().Before(r.asyncPollUntil)
		if pollAsync && asyncWake == nil {
			asyncTimer.Reset(12 * time.Millisecond)
			asyncWake = asyncTimer.C
		} else if !pollAsync && asyncWake != nil {
			asyncTimer.Stop()
			asyncWake = nil
		}
		select {
		case <-r.stopCh:
			return
		case req := <-r.screenshots:
			req <- r.snapshotBackBuffer()
		case <-asyncWake:
			asyncWake = nil
			r.pumpAsyncEvents(false, false)
			if r.mftOutputFailed {
				r.recoverDecoder(r.mftCodec)
			}
		case <-r.resizeWake:
			if r.applyPendingResize() && r.presentedCount > 0 && !r.mftOutputFailed {
				r.drawNV12()
			}
			if r.mftOutputFailed {
				r.recoverDecoder(r.mftCodec)
			}
		case f := <-r.queue.Frames():
			if r.sess != nil && r.sess.routed().attempt.Load() != f.Owner {
				r.awaitingIDR = true
				continue
			}
			r.applyPendingResize()
			if r.gpuLost {
				continue
			}
			if r.mftOutputFailed {
				r.recoverDecoder(r.mftCodec)
			}
			r.handleFrame(f)
		}
	}
}

func (r *winRenderer) handleFrame(f decoder.Frame[*attempt]) {
	if f.Owner != nil && !f.QueuedAt.IsZero() && time.Since(f.QueuedAt) >= 65*time.Millisecond {
		f.Owner.lateAV1.Add(1)
	}
	if f.HDR10 && r.sess != nil && r.sess.hdr10Rejected.Load() {
		r.sess.rejectHDR10(f.Owner)
		return
	}
	want444 := !f.HDR10 && r.sess != nil && r.sess.routed().chroma444.Load()
	// Even with the same codec the old transform can still have delayed
	// samples. Main and Main10 use different surfaces even on one route.
	if r.mft == nil || r.mftOwner != f.Owner || r.mftCodec != f.Codec || r.mftChroma444 != want444 || r.mftHDR10 != f.HDR10 {
		r.releaseMFT()
		r.mftOwner = f.Owner
		r.mftHDR10 = f.HDR10
		r.awaitingIDR = true
	}
	if f.HDR10 {
		// Revalidate the stream's Main10/PQ VUI at each encoder restart.
		// The transport flag alone cannot justify switching the display.
		key := stream.DecoderAccessUnitReady(f.Data, true)
		if f.Codec != "H.265" || key && !stream.HDR10SPS(f.Data) {
			log.Printf("[viewer/win] invalid HDR10 stream, requesting SDR")
			r.recoverDecoder(f.Codec)
			return
		}
		if r.awaitingIDR && !key {
			r.sess.requestDecoderKeyframe()
			return
		}
	} else if r.awaitingIDR && !decoder.Keyframe(f.Data, f.Codec) {
		r.sess.requestDecoderKeyframe()
		return
	}
	if r.awaitingIDR {
		if r.mft == nil {
			width, height := 1920, 1080
			if f.Codec == "AV1" {
				var ok bool
				width, height, _, ok = stream.AV1Config(f.Data)
				if !ok {
					r.recoverDecoder(f.Codec)
					return
				}
			}
			if err := r.initMFT(f.Codec, want444, f.HDR10, width, height); err != nil {
				log.Printf("[viewer/win] initMFT(codec=%s, chroma444=%v, hdr10=%v) failed: %v", f.Codec, want444, f.HDR10, err)
				r.recoverDecoder(f.Codec)
				return
			}
		}
		r.awaitingIDR = false
	}

	r.mftOutputFailed = false
	if err := r.feedMFT(f.Data); err != nil {
		if r.decodeErrCount < 8 {
			r.decodeErrCount++
			log.Printf("[viewer/win] feedMFT(codec=%s, async=%v, len=%d) failed: %v", f.Codec, r.mftIsAsync, len(f.Data), err)
		}
		r.recoverDecoder(f.Codec)
		return
	}
	if r.mftIsAsync {
		// Wait briefly for the GPU to finish decoding this frame so interactive desktop frames
		// (especially from on-demand macOS ScreenCaptureKit) present immediately instead of stalling.
		r.asyncPollUntil = time.Now().Add(time.Second)
		r.pumpAsyncEvents(false, true)
	} else {
		r.drainMFT()
	}
	if r.gpuLost {
		return
	}
	if r.mftOutputFailed {
		r.recoverDecoder(f.Codec)
		return
	}

	if r.presentedCount == 0 {
		r.fedWithoutPresent++
		if r.fedWithoutPresent >= 15 {
			r.recoverDecoder(f.Codec)
		}
	} else {
		r.fedWithoutPresent = 0
	}
}

func (r *winRenderer) recoverVideoDevice() bool {
	log.Print("[viewer/win] D3D11 device lost, rebuilding the renderer")
	r.releaseAll()
	r.awaitingIDR = true
	r.mftOutputFailed = false
	r.swapPQ = false
	for {
		select {
		case <-r.stopCh:
			return false
		default:
		}
		if err := r.initD3D11(); err == nil {
			r.gpuLost = false
			r.clearBlack()
			if !r.gpuLost {
				r.sess.requestDecoderKeyframe()
				return true
			}
		} else {
			log.Printf("[viewer/win] D3D11 rebuild failed: %v", err)
		}
		r.releaseAll()
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-r.stopCh:
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

func (r *winRenderer) recoverDecoder(codec string) {
	if r.checkDeviceRemoved() {
		return
	}
	r.releaseMFT()
	r.mftOutputFailed = false
	r.awaitingIDR = true
	r.fedWithoutPresent = 0
	if r.sess != nil {
		active := r.sess.routed()
		if !active.live(r.mftOwner) {
			return
		}
		switch {
		case r.mftHDR10:
			r.sess.rejectHDR10(r.mftOwner)
			return
		case codec == "AV1" && !active.fixedShare.Load():
			active.rejectAV1(av1DecoderFailed)
			return
		case active.chroma444.Load():
			log.Printf("[viewer/win] decoder failed with 4:4:4 enabled; requesting 4:2:0")
			r.sess.SetChroma444(false)
		case codec != "H.264" && !active.preferH264.Load() && !active.codecRejected.Swap(true):
			log.Printf("[viewer/win] %s decoder failed", codec)
			go active.decoderUnavailable()
		}
	}
	r.sess.requestDecoderKeyframe()
}

func (r *winRenderer) requireAV1Hardware() bool {
	return r.probeHardwareAV1 || (r.sess != nil && !r.sess.fixedShare.Load() && r.sess.automaticAV1Request("av1"))
}

func (r *winRenderer) initMFT(codec string, want444, hdr10 bool, width, height int) error {
	if codec == "AV1" && r.requireAV1Hardware() {
		// The actual sequence header can differ from the device-list hint,
		// notably after a display change or a relay quality transition.
		if err := r.checkAV1Size(width, height); err != nil {
			return err
		}
	}
	if hdr10 && (codec != "H.265" || want444 || r.dxgiMgr == nil) {
		return fmt.Errorf("HDR10 requires HEVC Main10 4:2:0 and a D3D11 device manager")
	}
	configure := func(mft *comObj) error {
		return r.configureMFT(mft, codec, want444, hdr10, width, height)
	}
	if codec == "H.264" {
		var mft *comObj
		hr, _, _ := procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidCMSH264DecoderMFT)),
			0,
			1, // CLSCTX_INPROC_SERVER
			uintptr(unsafe.Pointer(&iidIMFTransform)),
			uintptr(unsafe.Pointer(&mft)),
		)
		if checkHR("CoCreateInstance(CMSH264DecoderMFT)", hr) == nil && mft != nil {
			return configure(mft)
		}
	}
	return enumerateVideoDecoderMFT(codec, hdr10, configure)
}

// Takes ownership of mft, including when its output format is unsuitable.
func (r *winRenderer) configureMFT(mft *comObj, codec string, want444, hdr10 bool, width, height int) (err error) {
	var evGen *comObj
	defer func() {
		if err != nil {
			evGen.release()
			mft.release()
		}
	}()
	isAsync := false
	d3dSet := false
	if attr, err := mft.object("GetAttributes", 8); err == nil {
		var asyncFlag uint32
		if int32(attr.call(7, unsafe.Pointer(&mfTransformAsync), unsafe.Pointer(&asyncFlag))) >= 0 && asyncFlag != 0 {
			isAsync = true
			attr.call(21, unsafe.Pointer(&mfTransformAsyncUnlock), 1)
		}
		attr.call(21, unsafe.Pointer(&mfLowLatency), 1)
		attr.call(21, unsafe.Pointer(&codecAPILowLatencyMode), 1)
		var aware uint32
		if r.dxgiMgr != nil && int32(attr.call(7, unsafe.Pointer(&mfSAD3D11Aware), unsafe.Pointer(&aware))) >= 0 && aware != 0 {
			if mft.invoke("MFT_MESSAGE_SET_D3D_MANAGER", 23, 2, r.dxgiMgr) == nil {
				d3dSet = true
			}
		}
		attr.release()
	}
	if codec == "AV1" && r.requireAV1Hardware() && !d3dSet {
		return fmt.Errorf("automatic AV1 requires a D3D11 decoder")
	}
	if hdr10 && !d3dSet {
		return fmt.Errorf("HEVC decoder does not accept D3D11 output")
	}

	if isAsync {
		evGen, err = mft.queryInterface(&iidIMFMediaEventGen)
		if err != nil {
			return fmt.Errorf("async MFT missing IMFMediaEventGenerator: %w", err)
		}
	}

	inType, err := makeMFVideoType(codec, hdr10, width, height)
	if err != nil {
		return err
	}
	err = mft.invoke("SetInputType", 15, 0, inType, 0)
	inType.release()
	if err != nil {
		return err
	}

	if err := selectDecoderOutput(mft, want444, hdr10); err != nil {
		return err
	}
	_ = mft.invoke("BeginStreaming", 23, 0x10000000, 0)
	_ = mft.invoke("StartOfStream", 23, 0x10000003, 0)
	if err := r.getMFTOutputInfo(mft, hdr10); err != nil {
		return err
	}
	r.updateOutputDimensions(mft)

	r.mft = mft
	r.mftEventGen = evGen
	r.mftCodec = codec
	r.presentedCount, r.fedWithoutPresent = 0, 0
	r.mftIsAsync = isAsync
	r.mftChroma444 = want444
	r.mftHDR10 = hdr10
	r.asyncNeedInput = 0
	log.Printf("[viewer/win] MFT ready (codec=%s, chroma444=%v, hdr10=%v, async=%v, d3d11=%v, outFlags=0x%x)", codec, want444, hdr10, isAsync, d3dSet, r.mftOutInfo.DwFlags)
	return nil
}

// MFT_OUTPUT_STREAM_PROVIDES_SAMPLES or CAN_PROVIDE_SAMPLES is required
// for DXVA textures. Never allocate an 8-bit system buffer for Main10.
func (r *winRenderer) getMFTOutputInfo(mft *comObj, hdr10 bool) error {
	r.mftOutInfo = mftOutputStreamInfo{}
	if err := mft.invoke("GetOutputStreamInfo", 7, 0, unsafe.Pointer(&r.mftOutInfo)); err != nil {
		return err
	}
	if hdr10 && r.mftOutInfo.DwFlags&0x300 == 0 {
		return fmt.Errorf("HEVC Main10 decoder requires system-memory output")
	}
	return nil
}

func mfVideoSubtype(codec string) guid {
	switch codec {
	case "AV1":
		return mfVideoFormatAV1
	case "H.265":
		return mfVideoFormatHEVC
	}
	return mfVideoFormatH264
}

// The AV1 Video Extension is optional. Exercise activation, input type
// and NV12 output selection before advertising it. Keep a stalled driver
// from blocking viewer startup or changing the UI thread's COM apartment.
func NativeAV1Supported(hardwareOnly bool, width, height int) bool {
	done := make(chan bool, 1)
	go func() { done <- probeAV1MFT(hardwareOnly, width, height) }()
	select {
	case ok := <-done:
		return ok
	case <-time.After(500 * time.Millisecond):
		return false
	}
}

func probeAV1MFT(hardwareOnly bool, width, height int) bool {
	if unsafe.Sizeof(uintptr(0)) != 8 || procMFTEnum2.Find() != nil || procMFStartup.Find() != nil || procMFShutdown.Find() != nil {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if checkHR("CoInitializeEx", hr) != nil {
		return false
	}
	defer procCoUninitialize.Call()
	hr, _, _ = procMFStartup.Call(0x00020070, 0)
	if checkHR("MFStartup", hr) != nil {
		return false
	}
	defer procMFShutdown.Call()
	probe := winRenderer{probeHardwareAV1: hardwareOnly}
	defer probe.releaseAll()
	if hardwareOnly {
		if procD3D11CreateDevice.Find() != nil || procMFCreateDXGIManager.Find() != nil ||
			probe.initVideoDevice() != nil || probe.dxgiMgr == nil {
			return false
		}
	}
	return probe.initMFT("AV1", false, false, width, height) == nil
}

// D3D11_VIDEO_DECODER_DESC for DXVA_ModeAV1_VLD_Profile0. Checking NV12
// alone does not guarantee that this GPU can decode the requested size.
type av1DecoderDesc struct {
	profile               guid
	width, height, format uint32
}

func (r *winRenderer) checkAV1Size(width, height int) error {
	if width <= 0 || height <= 0 || width > 16384 || height > 16384 || r.dev == nil {
		return fmt.Errorf("invalid hardware AV1 surface %dx%d", width, height)
	}
	desc := av1DecoderDesc{
		profile: guid{0xb8be4ccb, 0xcf53, 0x46ba, [8]byte{0x8d, 0x59, 0xd6, 0xb8, 0xa6, 0xda, 0x5d, 0x2a}},
		width:   uint32(width), height: uint32(height), format: 103, // DXGI_FORMAT_NV12
	}
	if err := r.checkDecoderFormat(&desc.profile, desc.format); err != nil {
		return err
	}
	video, err := r.dev.queryInterface(&iidVideoDevice)
	if err != nil {
		return err
	}
	defer video.release()
	var count uint32
	if err := video.invoke("GetVideoDecoderConfigCount", 14, unsafe.Pointer(&desc), unsafe.Pointer(&count)); err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("no hardware AV1 configuration for %dx%d", width, height)
	}
	return nil
}

func enumerateVideoDecoderMFT(codec string, hdr10 bool, configure func(*comObj) error) error {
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
		var list **comObj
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
		if err := checkHR("MFTEnum2(decoder)", hr); err != nil {
			lastErr = err
			continue
		}
		if list != nil {
			cands := unsafe.Slice(list, n)
			configured := false
			for _, a := range cands {
				if !configured {
					if mft, err := a.object("ActivateObject", 33, unsafe.Pointer(&iidIMFTransform)); err == nil {
						lastErr = configure(mft)
						configured = lastErr == nil
					} else {
						lastErr = err
					}
				}
				a.release()
			}
			procCoTaskMemFree.Call(uintptr(unsafe.Pointer(list)))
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

func makeMFVideoType(codec string, hdr10 bool, width, height int) (*comObj, error) {
	var mt *comObj
	hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt)))
	if err := checkHR("MFCreateMediaType", hr); err != nil {
		return nil, err
	}
	subtype := mfVideoSubtype(codec)
	mt.call(24, unsafe.Pointer(&mfMtMajorType), unsafe.Pointer(&mfMediaTypeVideo))
	mt.call(24, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&subtype))
	mt.call(22, unsafe.Pointer(&mfMtFrameSize), uint64(width)<<32|uint64(height)) // Initial hint; decoder updates via STREAM_CHANGE
	mt.call(21, unsafe.Pointer(&mfMtInterlaceMode), 2)                            // Progressive
	if hdr10 {
		for _, a := range hdr10DecoderAttributes {
			if err := mt.invoke("SetUINT32(Main10)", 21, unsafe.Pointer(a.id), a.value); err != nil {
				mt.release()
				return nil, err
			}
		}
	}
	return mt, nil
}

var (
	mfVideoFormatP010    = guid{0x30313050, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfMtMpeg2Profile     = guid{0xad76a80b, 0x2d5c, 0x4e0b, [8]byte{0xb3, 0x75, 0x64, 0xe5, 0x20, 0x13, 0x70, 0x36}}
	mfMtTransferFunction = guid{0x5fb0fce9, 0xbe5c, 0x4935, [8]byte{0xa8, 0x11, 0xec, 0x83, 0x8f, 0x8e, 0xed, 0x93}}
	mfMtVideoPrimaries   = guid{0xdbfbe4d7, 0x0740, 0x4ee0, [8]byte{0x81, 0x92, 0x85, 0x0a, 0xb0, 0xe2, 0x19, 0x35}}
	// MF video enums use different values from HEVC VUI code points.
	hdr10DecoderAttributes = [...]struct {
		id    *guid
		value uint32
	}{
		{&mfMtMpeg2Profile, 2},      // eAVEncH265VProfile_Main_420_10
		{&mfMtTransferFunction, 15}, // MFVideoTransFunc_2084
		{&mfMtVideoPrimaries, 9},    // MFVideoPrimaries_BT2020
		{&mfMtYUVMatrix, 4},         // MFVideoTransferMatrix_BT2020_10
		{&mfMtNominalRange, 2},      // MFNominalRange_16_235
	}
)

func selectDecoderOutput(mft *comObj, want444, hdr10 bool) error {
	var nv12Fallback *comObj
	for i := uint32(0); i < 32; i++ {
		mt, err := mft.object("GetOutputAvailableType", 14, uint32(0), i)
		if err != nil {
			break
		}
		var sub guid
		hr := mt.call(10, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&sub)) // GetGUID = slot 10
		if int32(hr) >= 0 {
			if hdr10 {
				if sub == mfVideoFormatP010 {
					err := mft.invoke("SetOutputType(P010)", 16, uint32(0), mt, uint32(0))
					mt.release()
					return err
				}
				mt.release()
				continue
			}
			if want444 && sub == mfVideoFormatAYUV {
				if err := mft.invoke("SetOutputType(AYUV)", 16, uint32(0), mt, uint32(0)); err == nil {
					mt.release()
					if nv12Fallback != nil {
						nv12Fallback.release()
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
		mt.release()
	}
	if hdr10 {
		return fmt.Errorf("HEVC Main10 decoder does not expose P010 output")
	}
	if nv12Fallback != nil {
		err := mft.invoke("SetOutputType(NV12)", 16, uint32(0), nv12Fallback, uint32(0))
		nv12Fallback.release()
		return err
	}
	return fmt.Errorf("decoder MFT does not expose AYUV or NV12 output")
}

func (r *winRenderer) updateOutputDimensions(mft *comObj) {
	r.swNV12, r.swStride = false, 0
	mt, err := mft.object("GetOutputCurrentType", 18, uint32(0))
	if err != nil {
		return
	}
	defer mt.release()

	var subtype guid
	r.swNV12 = int32(mt.call(10, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&subtype))) >= 0 && subtype == mfVideoFormatNV12
	var stride uint32
	if int32(mt.call(7, unsafe.Pointer(&mfMtDefaultStride), unsafe.Pointer(&stride))) >= 0 {
		r.swStride = int32(stride)
	}

	var packed uint64
	if int32(mt.call(8, unsafe.Pointer(&mfMtFrameSize), unsafe.Pointer(&packed))) >= 0 && packed != 0 {
		w := uint32(packed >> 32)
		h := uint32(packed & 0xffffffff)
		if w > 0 && h > 0 {
			r.codedW, r.codedH = w, h
			r.visW, r.visH = w, h
		}
	}
	// Prefer the minimum display aperture to the geometric aperture so
	// padded DXVA surfaces don't introduce a bottom/right border.
	for _, id := range []*guid{&mfMtMinDisplayAperture, &mfMtGeometricAperture} {
		var area [4]int32 // MFVideoArea: OffsetX, OffsetY, cx, cy
		var cb uint32
		if int32(mt.call(15, unsafe.Pointer(id), unsafe.Pointer(&area[0]), uint32(16), unsafe.Pointer(&cb))) >= 0 && cb == 16 &&
			area[2] > 0 && area[3] > 0 && uint32(area[2]) <= r.codedW && uint32(area[3]) <= r.codedH {
			r.visW, r.visH = uint32(area[2]), uint32(area[3])
			break
		}
	}
	if r.visW > 0 && r.visH > 0 {
		r.videoW.Store(int32(r.visW))
		r.videoH.Store(int32(r.visH))
	}
	// Detect YUV transfer matrix (BT.709=1, BT.601=2) and nominal range (Full=1, Video=2).
	var matrix, nomRange uint32
	isBT601 := int32(mt.call(7, unsafe.Pointer(&mfMtYUVMatrix), unsafe.Pointer(&matrix))) >= 0 && matrix == 2
	isFull := int32(mt.call(7, unsafe.Pointer(&mfMtNominalRange), unsafe.Pointer(&nomRange))) >= 0 && nomRange == 1
	cm := float32(0)
	if isBT601 {
		cm += 1
	}
	if isFull {
		cm += 2
	}
	r.colorMode = cm
}

func (r *winRenderer) pumpAsyncEvents(waitNeedInput, waitOutput bool) {
	if r.mftEventGen == nil {
		return
	}
	const (
		mfEventFlagNoWait  = uint32(1)
		meTransformNeedIn  = uint32(601) // METransformNeedInput (METransformUnknown=600)
		meTransformHaveOut = uint32(602) // METransformHaveOutput
		mfENoEventsAvail   = uint32(0xc00d3e80)
	)
	maxWait := 12 * time.Millisecond
	if waitNeedInput {
		maxWait = 60 * time.Millisecond
	}
	deadline := time.Now().Add(maxWait)
	gotOutput := false
	for i := 0; i < 64; i++ {
		var ev *comObj
		hr := r.mftEventGen.call(3, mfEventFlagNoWait, unsafe.Pointer(&ev)) // IMFMediaEventGenerator::GetEvent(NO_WAIT)
		if uint32(hr) == mfENoEventsAvail {
			needWaitIn := waitNeedInput && r.asyncNeedInput <= 0
			// Don't block waiting for output if newer frames are already queued.
			needWaitOut := waitOutput && !gotOutput && len(r.queue.Frames()) == 0
			if (!needWaitIn && !needWaitOut) || time.Now().After(deadline) {
				return
			}
			select {
			case <-r.stopCh:
				return
			case <-time.After(time.Millisecond):
			}
			continue
		}
		if int32(hr) < 0 || ev == nil {
			return
		}
		var evType uint32
		_ = ev.call(33, unsafe.Pointer(&evType)) // IMFMediaEvent::GetType
		ev.release()
		switch evType {
		case meTransformNeedIn:
			r.asyncNeedInput++
		case meTransformHaveOut:
			if r.drainMFTOnce() {
				gotOutput = true
			}
			if r.gpuLost || r.mftOutputFailed {
				return
			}
		}
	}
}

func (r *winRenderer) feedMFT(annexB []byte) error {
	if r.mftIsAsync {
		r.pumpAsyncEvents(true, false)
		if r.asyncNeedInput <= 0 {
			return fmt.Errorf("async MFT did not emit METransformNeedInput")
		}
		r.asyncNeedInput--
	}

	var sample, buf *comObj
	hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if err := checkHR("MFCreateSample", hr); err != nil {
		return err
	}
	defer sample.release()

	hr, _, _ = procMFCreateMemoryBuffer.Call(uintptr(len(annexB)), uintptr(unsafe.Pointer(&buf)))
	if err := checkHR("MFCreateMemoryBuffer", hr); err != nil {
		return err
	}
	defer buf.release()

	var ptr *byte
	if err := buf.invoke("Lock", 3, unsafe.Pointer(&ptr), 0, 0); err != nil {
		return err
	}
	copy(unsafe.Slice(ptr, len(annexB)), annexB)
	buf.call(4) // Unlock
	if err := buf.invoke("SetCurrentLength", 6, uint32(len(annexB))); err != nil {
		return err
	}
	if err := sample.invoke("AddBuffer", 42, buf); err != nil {
		return err
	}
	sample.call(36, r.framePTS)
	sample.call(38, int64(166667))
	r.framePTS += 166667

	hr = r.mft.call(24, uint32(0), sample, uint32(0))
	if uint32(hr) == 0xc00d36b5 && !r.mftIsAsync { // MF_E_NOTACCEPTING
		r.drainMFT()
		hr = r.mft.call(24, uint32(0), sample, uint32(0))
	}
	return checkHR("ProcessInput", hr)
}

func (r *winRenderer) drainMFT() {
	for i := 0; i < 8; i++ {
		if !r.drainMFTOnce() {
			return
		}
	}
}

type mftDrainResult uint8

const (
	mftNoOutput mftDrainResult = iota
	mftSampleReady
	mftStreamChanged
)

func (r *winRenderer) drainMFTOnce() bool {
	const maxStreamChanges = 8
	for range maxStreamChanges {
		switch r.drainMFTOutput() {
		case mftSampleReady:
			return true
		case mftNoOutput:
			return false
		}
	}
	log.Print("[viewer/win] repeated MFT stream changes without a sample")
	r.mftOutputFailed = true
	return false
}

func (r *winRenderer) drainMFTOutput() mftDrainResult {
	if r.gpuLost {
		return mftNoOutput
	}
	var out mftOutputDataBuffer
	var allocSample *comObj
	if r.mftOutInfo.DwFlags&0x300 == 0 {
		size := r.mftOutInfo.CbSize
		if size < 4<<20 {
			size = 4 << 20
		}
		var s, b *comObj
		if hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&s))); int32(hr) < 0 || s == nil {
			return mftNoOutput
		}
		if hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(size), uintptr(unsafe.Pointer(&b))); int32(hr) < 0 || b == nil {
			s.release()
			return mftNoOutput
		}
		s.call(42, b)
		b.release()
		out.PSample = s
		allocSample = s
	}

	var status uint32
	hr := r.mft.call(25, uint32(0), uint32(1), unsafe.Pointer(&out), unsafe.Pointer(&status))
	if out.PEvents != nil {
		out.PEvents.release()
	}
	if allocSample != nil {
		defer allocSample.release()
	}
	if out.PSample != nil && out.PSample != allocSample {
		defer out.PSample.release()
	}

	switch uint32(hr) {
	case 0xc00d6d72: // MF_E_TRANSFORM_NEED_MORE_INPUT
		return mftNoOutput
	case 0xc00d6d61: // MF_E_TRANSFORM_STREAM_CHANGE
		if err := selectDecoderOutput(r.mft, r.mftChroma444, r.mftHDR10); err != nil {
			log.Printf("[viewer/win] STREAM_CHANGE output selection failed: %v", err)
			r.mftOutputFailed = true
			return mftNoOutput
		}
		if err := r.getMFTOutputInfo(r.mft, r.mftHDR10); err != nil {
			log.Printf("[viewer/win] STREAM_CHANGE output info failed: %v", err)
			r.mftOutputFailed = true
			return mftNoOutput
		}
		r.updateOutputDimensions(r.mft)
		// An async output notification can cover a format change and the sample.
		return mftStreamChanged
	}

	if int32(hr) < 0 {
		if r.decodeErrCount < 8 {
			r.decodeErrCount++
			log.Printf("[viewer/win] ProcessOutput failed: HRESULT=0x%08x", uint32(hr))
		}
		r.mftOutputFailed = true
		return mftNoOutput
	}
	if out.PSample != nil {
		r.presentSample(out.PSample)
	}
	return mftSampleReady
}

// Count both DXVA textures and system-memory output. Otherwise the startup
// watchdog resets a working software decoder after every 15 input frames.
func (r *winRenderer) presentDecoded(path string, w, h uint32) {
	if !r.drawNV12() {
		return
	}
	if r.presentedCount == 0 {
		log.Printf("[viewer/win] first frame presented via %s (%dx%d)", path, w, h)
	}
	r.presentedCount++
	if r.sess != nil {
		r.sess.routed().presentedWithHDR10(r.mftOwner, r.mftCodec, r.mftHDR10)
	}
}

func (r *winRenderer) presentSample(sample *comObj) {
	if r.sess != nil && !r.sess.routed().live(r.mftOwner) {
		return
	}
	buf, err := sample.object("GetBufferByIndex", 40, uint32(0))
	if err != nil {
		if r.mftHDR10 {
			r.mftOutputFailed = true
		}
		return
	}
	defer buf.release()

	// A P010 DXVA surface stays on the GPU all the way to the swap chain.
	if dxgiBuf, err := buf.queryInterface(&iidIMFDXGIBuffer); err == nil {
		defer dxgiBuf.release()
		if tex, err := dxgiBuf.object("GetResource", 3, unsafe.Pointer(&iidID3D11Texture2)); err == nil {
			defer tex.release()
			var subIdx uint32
			if err := dxgiBuf.invoke("GetSubresourceIndex", 4, unsafe.Pointer(&subIdx)); err != nil && r.mftHDR10 {
				r.mftOutputFailed = true
				return
			}
			var desc d3d11Texture2DDesc
			tex.call(10, unsafe.Pointer(&desc))
			if desc.Format == 100 && !r.mftHDR10 && desc.Width > 0 && desc.Height > 0 {
				if r.ensureAYUVTexture(desc.Width, desc.Height) == nil {
					box := d3d11Box{Right: desc.Width, Bottom: desc.Height, Back: 1}
					r.dc.call(46, r.ayuvTex, uint32(0), uint32(0), uint32(0), uint32(0), tex, subIdx, unsafe.Pointer(&box))
					r.useSW = false
					r.useAYUV = true
					r.presentDecoded("D3D11 GPU AYUV 4:4:4", desc.Width, desc.Height)
					return
				}
			}
			format, path := uint32(103), "D3D11 GPU NV12"
			if r.mftHDR10 {
				format, path = winvideo.FormatP010, "D3D11 GPU P010 HDR10"
			}
			if desc.Format == format && desc.Width > 0 && desc.Height > 0 {
				if r.ensurePlanarTexture(desc.Width, desc.Height, r.mftHDR10) == nil {
					box := d3d11Box{Right: desc.Width, Bottom: desc.Height, Back: 1}
					r.dc.call(46, r.nv12Tex, uint32(0), uint32(0), uint32(0), uint32(0), tex, subIdx, unsafe.Pointer(&box))
					r.useSW = false
					r.useAYUV = false
					r.presentDecoded(path, desc.Width, desc.Height)
					return
				}
			}
		}
	}

	if r.mftHDR10 {
		// Never reinterpret a 16-bit P010 plane as software NV12.
		log.Printf("[viewer/win] missing usable DXVA P010 surface, requesting SDR")
		r.mftOutputFailed = true
		return
	}

	if r.mftCodec == "AV1" && r.requireAV1Hardware() {
		// The MFT can accept a device manager but still output CPU frames.
		r.mftOutputFailed = true
		return
	}

	w, h := r.codedW, r.codedH
	if w == 0 || h == 0 {
		w, h = r.visW, r.visH
	}
	if !r.swNV12 || w == 0 || h == 0 || w > 16384 || h > 16384 || w%2 != 0 || h%2 != 0 {
		r.mftOutputFailed = true
		return
	}
	if !r.presentSystemNV12(buf, w, h) {
		r.mftOutputFailed = true
	}
}

func (r *winRenderer) presentSystemNV12(buf *comObj, w, h uint32) bool {
	if plane, err := buf.queryInterface(&iidIMF2DBuffer2); err == nil {
		defer plane.release()
		var start, row0 *byte
		var pitch int32
		var length uint32
		if err := plane.invoke("Lock2DSize", 10, uint32(1), unsafe.Pointer(&row0), unsafe.Pointer(&pitch),
			unsafe.Pointer(&start), unsafe.Pointer(&length)); err == nil {
			first, base := uintptr(unsafe.Pointer(row0)), uintptr(unsafe.Pointer(start))
			uploaded := false
			if start != nil && row0 != nil && first >= base && first-base < uintptr(length) {
				data := unsafe.Slice(start, int(length))[first-base:]
				uploaded = r.uploadNV12(data, w, h, int(pitch))
			}
			plane.call(4) // Unlock2D before trying a contiguous copy.
			if uploaded {
				return true
			}
		}
	}
	if plane, err := buf.queryInterface(&iidIMF2DBuffer); err == nil {
		defer plane.release()
		var length uint32
		if int32(plane.call(7, unsafe.Pointer(&length))) >= 0 && length == w*h*3/2 {
			if cap(r.swCopy) < int(length) {
				r.swCopy = make([]byte, int(length))
			}
			data := r.swCopy[:length]
			if int32(plane.call(8, unsafe.Pointer(&data[0]), length)) >= 0 {
				return r.uploadNV12(data, w, h, int(w))
			}
		}
		return false
	}

	var ptr *byte
	var length uint32
	if err := buf.invoke("Lock", 3, unsafe.Pointer(&ptr), 0, unsafe.Pointer(&length)); err != nil {
		return false
	}
	defer buf.call(4)
	if ptr == nil {
		return false
	}
	pitch := r.swStride
	if pitch == 0 && length == w*h*3/2 {
		pitch = int32(w)
	}
	return r.uploadNV12(unsafe.Slice(ptr, int(length)), w, h, int(pitch))
}

func (r *winRenderer) uploadNV12(src []byte, w, h uint32, pitch int) bool {
	y, uv, ok := winvideo.NV12Planes(src, int(w), int(h), pitch)
	if !ok || r.ensureSWTextures(w, h) != nil {
		return false
	}
	if !r.uploadNV12Plane(r.swTexY, y, int(w), int(h), pitch) ||
		!r.uploadNV12Plane(r.swTexUV, uv, int(w), int(h/2), pitch) {
		return false
	}
	r.useSW = true
	r.useAYUV = false
	r.presentDecoded("system-memory NV12", w, h)
	return true
}

func (r *winRenderer) uploadNV12Plane(texture *comObj, src []byte, width, height, pitch int) bool {
	var mapped struct {
		Data       *byte
		RowPitch   uint32
		DepthPitch uint32
	}
	if int32(r.dc.call(14, texture, uint32(0), uint32(4), uint32(0), unsafe.Pointer(&mapped))) < 0 {
		return false
	}
	defer r.dc.call(15, texture, uint32(0))
	dstPitch := int(mapped.RowPitch)
	if mapped.Data == nil || dstPitch < width {
		return false
	}
	dst := unsafe.Slice(mapped.Data, dstPitch*(height-1)+width)
	for row := 0; row < height; row++ {
		copy(dst[row*dstPitch:row*dstPitch+width], src[row*pitch:row*pitch+width])
	}
	return true
}

func (r *winRenderer) releaseMFT() {
	if r.mftEventGen != nil {
		r.mftEventGen.release()
		r.mftEventGen = nil
	}
	if r.mft != nil {
		r.mft.release()
		r.mft = nil
	}
	r.mftIsAsync = false
	r.asyncPollUntil = time.Time{}
	r.swNV12, r.swStride = false, 0
	r.swCopy = nil
	r.presentedCount = 0
	r.asyncNeedInput = 0
}
