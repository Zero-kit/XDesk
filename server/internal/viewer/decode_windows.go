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

type encodedFrame struct {
	data   []byte
	isHEVC bool
}

type winRenderer struct {
	hwnd uintptr
	sess *Session

	frameCh  chan encodedFrame
	stopCh   chan struct{}
	doneCh   chan struct{}
	stopOnce sync.Once

	resizeMu sync.Mutex
	wantW    uint32
	wantH    uint32
	resized  bool

	rotation atomic.Int32
	videoW   atomic.Int32
	videoH   atomic.Int32

	// D3D11 resources (owned by render goroutine)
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

	swTexY  *comObj
	swTexUV *comObj
	swSrvY  *comObj
	swSrvUV *comObj
	swW     uint32
	swH     uint32
	useSW   bool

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
	mftIsHEVC         bool
	mftIsAsync        bool
	asyncNeedInput    int
	mftOutInfo        mftOutputStreamInfo
	awaitingIDR       bool
	droppedQueued     atomic.Bool
	lastKeyframeAt    time.Time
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
		frameCh:     make(chan encodedFrame, 3),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
		wantW:       initW,
		wantH:       initH,
		awaitingIDR: true,
	}
	go r.run()
	return r
}

func (r *winRenderer) enqueue(data []byte, isHEVC bool) {
	if len(data) == 0 {
		return
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case <-r.stopCh:
		return
	case r.frameCh <- encodedFrame{data: cp, isHEVC: isHEVC}:
	default:
		// Drop oldest queued frame to keep decode latency minimal, and mark broken reference chain.
		select {
		case <-r.frameCh:
			r.droppedQueued.Store(true)
		default:
		}
		select {
		case r.frameCh <- encodedFrame{data: cp, isHEVC: isHEVC}:
		default:
			r.droppedQueued.Store(true)
		}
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

	if err := r.initD3D11(); err != nil {
		log.Printf("[viewer/win] D3D11 init failed: %v", err)
		return
	}
	defer r.releaseAll()

	r.clearBlack()

	resizeTick := time.NewTicker(12 * time.Millisecond)
	defer resizeTick.Stop()

	for {
		select {
		case <-r.stopCh:
			return
		case <-resizeTick.C:
			if r.mftIsAsync {
				r.pumpAsyncEvents(false, false)
			}
			if r.applyPendingResize() && (r.nv12Tex != nil || r.swTexY != nil) {
				r.drawNV12()
			}
		case f := <-r.frameCh:
			r.applyPendingResize()
			r.handleFrame(f)
		}
	}
}

func annexBHasIDR(data []byte, isHEVC bool) bool {
	n := len(data)
	for i := 0; i+3 < n; i++ {
		sc := 0
		if data[i] == 0 && data[i+1] == 0 {
			if data[i+2] == 1 {
				sc = 3
			} else if i+4 < n && data[i+2] == 0 && data[i+3] == 1 {
				sc = 4
			}
		}
		if sc > 0 && i+sc < n {
			b := data[i+sc]
			if isHEVC {
				nt := (b >> 1) & 0x3F
				if nt >= 16 && nt <= 21 {
					return true
				}
			} else {
				if b&0x1F == 5 {
					return true
				}
			}
			i += sc
		}
	}
	return false
}

func (r *winRenderer) handleFrame(f encodedFrame) {
	if r.mft == nil || r.mftIsHEVC != f.isHEVC {
		r.releaseMFT()
		if err := r.initMFT(f.isHEVC); err != nil {
			log.Printf("[viewer/win] initMFT(hevc=%v) failed: %v", f.isHEVC, err)
			if f.isHEVC && r.sess != nil && time.Since(r.lastKeyframeAt) >= 2*time.Second {
				r.lastKeyframeAt = time.Now()
				log.Printf("[viewer/win] HEVC decoder unavailable; requesting host fallback to H.264")
				r.sess.PreferH264()
			}
			return
		}
		r.awaitingIDR = true
	}
	if r.droppedQueued.Swap(false) && !annexBHasIDR(f.data, f.isHEVC) {
		r.awaitingIDR = true
	}
	if r.awaitingIDR {
		if !annexBHasIDR(f.data, f.isHEVC) {
			if time.Since(r.lastKeyframeAt) >= 350*time.Millisecond {
				r.lastKeyframeAt = time.Now()
				if r.sess != nil {
					r.sess.RequestKeyframe()
				}
			}
			return
		}
		r.awaitingIDR = false
	}

	if err := r.feedMFT(f.data); err != nil {
		if r.decodeErrCount < 8 {
			r.decodeErrCount++
			log.Printf("[viewer/win] feedMFT(hevc=%v, async=%v, len=%d) failed: %v", f.isHEVC, r.mftIsAsync, len(f.data), err)
		}
		r.releaseMFT()
		r.awaitingIDR = true
		if r.sess != nil {
			if f.isHEVC && r.presentedCount == 0 && r.decodeErrCount >= 2 {
				log.Printf("[viewer/win] HEVC decode failed before first frame; falling back to H.264")
				r.sess.PreferH264()
			} else {
				r.sess.RequestKeyframe()
			}
		}
		return
	}
	if r.mftIsAsync {
		// Wait briefly for the GPU to finish decoding this frame so interactive desktop frames
		// (especially from on-demand macOS ScreenCaptureKit) present immediately instead of stalling.
		r.pumpAsyncEvents(false, true)
	} else {
		r.drainMFT()
	}

	if r.presentedCount == 0 {
		r.fedWithoutPresent++
		// If MFT accepts 15+ frames without outputting a single decoded frame (e.g. H.264 4:4:4
		// unsupported by CMSH264DecoderMFT or AMD/Windows HEVC MFT silent stall), fall back cleanly.
		if r.fedWithoutPresent >= 15 {
			r.fedWithoutPresent = 0
			r.releaseMFT()
			r.awaitingIDR = true
			if r.sess != nil {
				if r.sess.chroma444.Load() {
					log.Printf("[viewer/win] decoder stalled with 4:4:4 enabled (0 frames presented); falling back to 4:2:0")
					r.sess.SetChroma444(false)
				} else if f.isHEVC {
					log.Printf("[viewer/win] HEVC decoder stalled (0 frames presented); falling back to H.264")
					r.sess.PreferH264()
				} else {
					r.sess.RequestKeyframe()
				}
			}
		}
	} else {
		r.fedWithoutPresent = 0
	}
}

func (r *winRenderer) initMFT(isHEVC bool) error {
	var mft *comObj
	if !isHEVC {
		hr, _, _ := procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidCMSH264DecoderMFT)),
			0,
			1, // CLSCTX_INPROC_SERVER
			uintptr(unsafe.Pointer(&iidIMFTransform)),
			uintptr(unsafe.Pointer(&mft)),
		)
		if checkHR("CoCreateInstance(CMSH264DecoderMFT)", hr) != nil {
			mft = nil
		}
	}
	if mft == nil {
		var err error
		mft, err = enumerateVideoDecoderMFT(isHEVC)
		if err != nil {
			return err
		}
	}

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

	var evGen *comObj
	if isAsync {
		var err error
		evGen, err = mft.queryInterface(&iidIMFMediaEventGen)
		if err != nil {
			mft.release()
			return fmt.Errorf("async MFT missing IMFMediaEventGenerator: %w", err)
		}
	}

	inType, err := makeMFVideoType(isHEVC)
	if err != nil {
		if evGen != nil {
			evGen.release()
		}
		mft.release()
		return err
	}
	err = mft.invoke("SetInputType", 15, 0, inType, 0)
	inType.release()
	if err != nil {
		if evGen != nil {
			evGen.release()
		}
		mft.release()
		return err
	}

	if err := selectNV12Output(mft); err != nil {
		if evGen != nil {
			evGen.release()
		}
		mft.release()
		return err
	}
	_ = mft.invoke("BeginStreaming", 23, 0x10000000, 0)
	_ = mft.invoke("StartOfStream", 23, 0x10000003, 0)
	_ = mft.invoke("GetOutputStreamInfo", 7, 0, unsafe.Pointer(&r.mftOutInfo))
	r.updateOutputDimensions(mft)

	r.mft = mft
	r.mftEventGen = evGen
	r.mftIsHEVC = isHEVC
	r.mftIsAsync = isAsync
	r.asyncNeedInput = 0
	log.Printf("[viewer/win] MFT ready (hevc=%v, async=%v, d3d11=%v, outFlags=0x%x)", isHEVC, isAsync, d3dSet, r.mftOutInfo.DwFlags)
	return nil
}

func enumerateVideoDecoderMFT(isHEVC bool) (*comObj, error) {
	subtype := mfVideoFormatH264
	if isHEVC {
		subtype = mfVideoFormatHEVC
	}
	in := mftRegisterTypeInfo{mfMediaTypeVideo, subtype}
	out := mftRegisterTypeInfo{mfMediaTypeVideo, mfVideoFormatNV12}
	// Prefer synchronous MFTs first; fall back to async/hardware MFTs (e.g. HEVC Video Extension).
	flagOrder := []uint32{
		1 | 4 | 0x40,     // SYNCMFT | HARDWARE | SORTANDFILTER
		1 | 2 | 4 | 0x40, // SYNCMFT | ASYNCMFT | HARDWARE | SORTANDFILTER
	}
	var lastErr error
	for _, flags := range flagOrder {
		var list **comObj
		var n uint32
		hr, _, _ := procMFTEnum2.Call(
			uintptr(unsafe.Pointer(&mfCategoryVideoDecoder)),
			uintptr(flags),
			uintptr(unsafe.Pointer(&in)),
			uintptr(unsafe.Pointer(&out)),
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
			var activated *comObj
			for _, a := range cands {
				if activated == nil {
					if mft, err := a.object("ActivateObject", 33, unsafe.Pointer(&iidIMFTransform)); err == nil {
						activated = mft
					}
				}
				a.release()
			}
			procCoTaskMemFree.Call(uintptr(unsafe.Pointer(list)))
			if activated != nil {
				return activated, nil
			}
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no MediaFoundation decoder MFT found (hevc=%v)", isHEVC)
}

func makeMFVideoType(isHEVC bool) (*comObj, error) {
	var mt *comObj
	hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt)))
	if err := checkHR("MFCreateMediaType", hr); err != nil {
		return nil, err
	}
	subtype := mfVideoFormatH264
	if isHEVC {
		subtype = mfVideoFormatHEVC
	}
	mt.call(24, unsafe.Pointer(&mfMtMajorType), unsafe.Pointer(&mfMediaTypeVideo))
	mt.call(24, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&subtype))
	mt.call(22, unsafe.Pointer(&mfMtFrameSize), uint64(1920)<<32|uint64(1080)) // Initial hint; decoder updates via STREAM_CHANGE
	mt.call(21, unsafe.Pointer(&mfMtInterlaceMode), 2)                         // Progressive
	return mt, nil
}

func selectNV12Output(mft *comObj) error {
	winUI.mu.Lock()
	want444 := winUI.chroma444
	winUI.mu.Unlock()
	var nv12Fallback *comObj
	for i := uint32(0); i < 32; i++ {
		mt, err := mft.object("GetOutputAvailableType", 14, uint32(0), i)
		if err != nil {
			break
		}
		var sub guid
		hr := mt.call(10, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&sub)) // GetGUID = slot 10
		if int32(hr) >= 0 {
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
	if nv12Fallback != nil {
		err := mft.invoke("SetOutputType(NV12)", 16, uint32(0), nv12Fallback, uint32(0))
		nv12Fallback.release()
		return err
	}
	return fmt.Errorf("decoder MFT does not expose AYUV or NV12 output")
}

func (r *winRenderer) updateOutputDimensions(mft *comObj) {
	mt, err := mft.object("GetOutputCurrentType", 18, uint32(0))
	if err != nil {
		return
	}
	defer mt.release()

	var packed uint64
	if int32(mt.call(8, unsafe.Pointer(&mfMtFrameSize), unsafe.Pointer(&packed))) >= 0 && packed != 0 {
		w := uint32(packed >> 32)
		h := uint32(packed & 0xffffffff)
		if w > 0 && h > 0 {
			r.codedW, r.codedH = w, h
			r.visW, r.visH = w, h
		}
	}
	// Check MF_MT_MINIMUM_DISPLAY_APERTURE (MFVideoArea = 16 bytes: OffsetX[4], OffsetY[4], cx[4], cy[4]).
	var area [4]int32
	var cb uint32
	if int32(mt.call(15, unsafe.Pointer(&mfMtMinDisplayAperture), unsafe.Pointer(&area[0]), uint32(16), unsafe.Pointer(&cb))) >= 0 && cb == 16 {
		if area[2] > 0 && area[3] > 0 {
			r.visW, r.visH = uint32(area[2]), uint32(area[3])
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
			// Don't block waiting for output if newer frames are already queued in frameCh.
			needWaitOut := waitOutput && !gotOutput && len(r.frameCh) == 0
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

func (r *winRenderer) drainMFTOnce() bool {
	var out mftOutputDataBuffer
	var allocSample *comObj
	if r.mftOutInfo.DwFlags&0x300 == 0 {
		size := r.mftOutInfo.CbSize
		if size < 4<<20 {
			size = 4 << 20
		}
		var s, b *comObj
		if hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&s))); int32(hr) < 0 || s == nil {
			return false
		}
		if hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(size), uintptr(unsafe.Pointer(&b))); int32(hr) < 0 || b == nil {
			s.release()
			return false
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

	switch uint32(hr) {
	case 0xc00d6d72: // MF_E_TRANSFORM_NEED_MORE_INPUT
		if allocSample != nil {
			allocSample.release()
		}
		return false
	case 0xc00d6d61: // MF_E_TRANSFORM_STREAM_CHANGE
		if allocSample != nil {
			allocSample.release()
		}
		if err := selectNV12Output(r.mft); err != nil {
			log.Printf("[viewer/win] STREAM_CHANGE selectNV12Output failed: %v", err)
			return false
		}
		_ = r.mft.invoke("GetOutputStreamInfo", 7, 0, unsafe.Pointer(&r.mftOutInfo))
		r.updateOutputDimensions(r.mft)
		// For async MFT, a single METransformHaveOutput can signal stream change before the actual sample.
		if r.mftIsAsync {
			return r.drainMFTOnce()
		}
		return true
	}

	if int32(hr) < 0 {
		if allocSample != nil {
			allocSample.release()
		}
		if r.decodeErrCount < 8 {
			r.decodeErrCount++
			log.Printf("[viewer/win] ProcessOutput failed: HRESULT=0x%08x", uint32(hr))
		}
		return false
	}
	if out.PSample != nil {
		r.presentSample(out.PSample)
		out.PSample.release()
	} else if allocSample != nil {
		allocSample.release()
	}
	return true
}

func (r *winRenderer) presentSample(sample *comObj) {
	buf, err := sample.object("GetBufferByIndex", 40, uint32(0))
	if err != nil {
		return
	}
	defer buf.release()

	// Fast GPU path: zero-copy D3D11 NV12 texture from DXVA decoder.
	if dxgiBuf, err := buf.queryInterface(&iidIMFDXGIBuffer); err == nil {
		defer dxgiBuf.release()
		if tex, err := dxgiBuf.object("GetResource", 3, unsafe.Pointer(&iidID3D11Texture2)); err == nil {
			defer tex.release()
			var subIdx uint32
			_ = dxgiBuf.invoke("GetSubresourceIndex", 4, unsafe.Pointer(&subIdx))
			var desc d3d11Texture2DDesc
			tex.call(10, unsafe.Pointer(&desc))
			if desc.Format == 100 && desc.Width > 0 && desc.Height > 0 {
				if r.ensureAYUVTexture(desc.Width, desc.Height) == nil {
					box := d3d11Box{Right: desc.Width, Bottom: desc.Height, Back: 1}
					r.dc.call(46, r.ayuvTex, uint32(0), uint32(0), uint32(0), uint32(0), tex, subIdx, unsafe.Pointer(&box))
					r.useSW = false
					r.useAYUV = true
					if r.presentedCount == 0 {
						log.Printf("[viewer/win] first frame presented via D3D11 GPU AYUV 4:4:4 (%dx%d)", desc.Width, desc.Height)
					}
					r.presentedCount++
					r.drawNV12()
					return
				}
			}
			if desc.Format == 103 && desc.Width > 0 && desc.Height > 0 {
				if r.ensureNV12Texture(desc.Width, desc.Height) == nil {
					box := d3d11Box{Right: desc.Width, Bottom: desc.Height, Back: 1}
					r.dc.call(46, r.nv12Tex, uint32(0), uint32(0), uint32(0), uint32(0), tex, subIdx, unsafe.Pointer(&box))
					r.useSW = false
					r.useAYUV = false
					if r.presentedCount == 0 {
						log.Printf("[viewer/win] first frame presented via D3D11 GPU NV12 (%dx%d)", desc.Width, desc.Height)
					}
					r.presentedCount++
					r.drawNV12()
					return
				}
			}
		}
	}

	// Software / system-memory NV12 fallback path using dynamic R8 + R8G8 textures (pitch-safe).
	w, h := r.codedW, r.codedH
	if w == 0 || h == 0 {
		w, h = r.visW, r.visH
	}
	if w == 0 || h == 0 {
		return
	}
	var ptr *byte
	var curLen uint32
	if err := buf.invoke("Lock", 3, unsafe.Pointer(&ptr), 0, unsafe.Pointer(&curLen)); err != nil {
		return
	}
	defer buf.call(4)
	if ptr == nil || curLen < w*h*3/2 {
		return
	}
	if r.ensureSWTextures(w, h) != nil {
		return
	}
	src := unsafe.Slice(ptr, curLen)
	type mappedSubresource struct {
		Data       *byte
		RowPitch   uint32
		DepthPitch uint32
	}
	var mp mappedSubresource
	// Map Y plane (D3D11_MAP_WRITE_DISCARD = 4)
	if int32(r.dc.call(14, r.swTexY, uint32(0), uint32(4), uint32(0), unsafe.Pointer(&mp))) >= 0 && mp.Data != nil {
		dst := unsafe.Slice(mp.Data, uint64(mp.RowPitch)*uint64(h))
		if mp.RowPitch == w {
			copy(dst[:uint64(w)*uint64(h)], src[:uint64(w)*uint64(h)])
		} else {
			for row := uint32(0); row < h; row++ {
				copy(dst[row*mp.RowPitch:row*mp.RowPitch+w], src[row*w:(row+1)*w])
			}
		}
		r.dc.call(15, r.swTexY, uint32(0))
	}
	// Map UV plane
	uvH := h / 2
	uvOff := w * h
	if int32(r.dc.call(14, r.swTexUV, uint32(0), uint32(4), uint32(0), unsafe.Pointer(&mp))) >= 0 && mp.Data != nil {
		dst := unsafe.Slice(mp.Data, uint64(mp.RowPitch)*uint64(uvH))
		if mp.RowPitch == w {
			copy(dst[:uint64(w)*uint64(uvH)], src[uvOff:uvOff+w*uvH])
		} else {
			for row := uint32(0); row < uvH; row++ {
				copy(dst[row*mp.RowPitch:row*mp.RowPitch+w], src[uvOff+row*w:uvOff+(row+1)*w])
			}
		}
		r.dc.call(15, r.swTexUV, uint32(0))
	}
	r.useSW = true
	r.drawNV12()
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
	r.asyncNeedInput = 0
}
