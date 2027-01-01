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
	"xdesk/server/internal/wincom"
	"xdesk/server/internal/winvideo"
)

type winRenderer struct {
	winHDRRenderer
	pacer winPacer
	hwnd  uintptr
	sess  *Session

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
	dev          *wincom.Object
	dc           *wincom.Object
	swapChain    *wincom.Object
	rtv          *wincom.Object
	dxgiMgr      *wincom.Object
	vs           *wincom.Object
	ps           *wincom.Object
	psAYUV       *wincom.Object
	sampler      *wincom.Object
	pointSampler *wincom.Object
	cbuf         *wincom.Object

	nv12Tex *wincom.Object
	srvY    *wincom.Object
	srvUV   *wincom.Object
	nv12W   uint32
	nv12H   uint32

	ayuvTex *wincom.Object
	srvAYUV *wincom.Object
	ayuvW   uint32
	ayuvH   uint32
	useAYUV bool

	swTexY   *wincom.Object
	swTexUV  *wincom.Object
	swSrvY   *wincom.Object
	swSrvUV  *wincom.Object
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
	mft               *decoder.Transform
	mftOwner          *attempt
	mftCodec          string
	probeHardwareAV1  bool
	mftChroma444      bool
	mftHDR10          bool
	mftOutputFailed   bool
	asyncNeedInput    int
	asyncPollUntil    time.Time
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
		queue:       decoder.NewWindows[*attempt](),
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

	if err := wincom.Initialize(); err != nil {
		log.Printf("[viewer/win] %v", err)
		return
	}
	defer wincom.Uninitialize.Call()

	hr, _, _ := procMFStartup.Call(0x00020070, 0)
	if err := wincom.CheckHR("MFStartup", hr); err != nil {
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
		eventWake := r.mft.EventWake()
		pollAsync := eventWake == nil && r.mft.Async() && time.Now().Before(r.asyncPollUntil)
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
			r.drainAsyncEvents()
		case <-eventWake:
			r.drainAsyncEvents()
		case <-r.pacer.fallbackWake:
			r.pacer.fallbackWake = nil
			if r.pacer.pending && r.readyToPresent() {
				r.flushPresentation()
				if r.mftOutputFailed {
					r.recoverDecoder(r.mftCodec)
				}
			}
		case ok := <-r.pacer.wake:
			r.finishFrameWait(ok)
			r.flushPresentation()
			if r.mftOutputFailed {
				r.recoverDecoder(r.mftCodec)
			}
		case <-r.resizeWake:
			if r.applyPendingResize() && r.presentedCount > 0 && !r.mftOutputFailed && !r.pacer.pending {
				r.presentDecoded("", 0, 0)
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
			log.Printf("[viewer/win] feedMFT(codec=%s, async=%v, len=%d) failed: %v", f.Codec, r.mft.Async(), len(f.Data), err)
		}
		r.recoverDecoder(f.Codec)
		return
	}
	if r.mft.Async() {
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

	if r.presentedCount == 0 && !r.pacer.pending {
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
	hardwareAV1 := codec == "AV1" && r.requireAV1Hardware()
	if hardwareAV1 {
		// The actual sequence header can differ from the device-list hint,
		// notably after a display change or a relay quality transition.
		if err := r.checkAV1Size(width, height); err != nil {
			return err
		}
	}
	transform, err := decoder.OpenTransform(decoder.TransformConfig{
		Codec: codec, Width: width, Height: height, Chroma444: want444, HDR10: hdr10,
		HardwareAV1: hardwareAV1, DXGIManager: r.dxgiMgr,
	})
	if err != nil {
		return err
	}
	r.mft = transform
	r.mftCodec, r.mftChroma444, r.mftHDR10 = codec, want444, hdr10
	r.presentedCount, r.fedWithoutPresent, r.asyncNeedInput = 0, 0, 0
	r.updateOutputDimensions()
	return nil
}

func (r *winRenderer) updateOutputDimensions() {
	f := r.mft.OutputFormat(decoder.OutputFormat{CodedW: r.codedW, CodedH: r.codedH, VisibleW: r.visW, VisibleH: r.visH, ColorMode: r.colorMode})
	r.codedW, r.codedH = f.CodedW, f.CodedH
	r.visW, r.visH = f.VisibleW, f.VisibleH
	r.swNV12, r.swStride, r.colorMode = f.NV12, f.Stride, f.ColorMode
	if r.visW > 0 && r.visH > 0 {
		r.videoW.Store(int32(r.visW))
		r.videoH.Store(int32(r.visH))
	}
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
	if unsafe.Sizeof(uintptr(0)) != 8 || !decoder.CanEnumerateTransforms() || procMFStartup.Find() != nil || procMFShutdown.Find() != nil {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if wincom.Initialize() != nil {
		return false
	}
	defer wincom.Uninitialize.Call()
	hr, _, _ := procMFStartup.Call(0x00020070, 0)
	if wincom.CheckHR("MFStartup", hr) != nil {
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
	profile               wincom.GUID
	width, height, format uint32
}

func (r *winRenderer) checkAV1Size(width, height int) error {
	if width <= 0 || height <= 0 || width > 16384 || height > 16384 || r.dev == nil {
		return fmt.Errorf("invalid hardware AV1 surface %dx%d", width, height)
	}
	desc := av1DecoderDesc{
		profile: wincom.GUID{Data1: 0xb8be4ccb, Data2: 0xcf53, Data3: 0x46ba, Data4: [8]byte{0x8d, 0x59, 0xd6, 0xb8, 0xa6, 0xda, 0x5d, 0x2a}},
		width:   uint32(width), height: uint32(height), format: 103, // DXGI_FORMAT_NV12
	}
	if err := r.checkDecoderFormat(&desc.profile, desc.format); err != nil {
		return err
	}
	video, err := r.dev.QueryInterface(&iidVideoDevice)
	if err != nil {
		return err
	}
	defer video.Release()
	var count uint32
	if err := video.Invoke("GetVideoDecoderConfigCount", 14, unsafe.Pointer(&desc), unsafe.Pointer(&count)); err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("no hardware AV1 configuration for %dx%d", width, height)
	}
	return nil
}

func (r *winRenderer) pumpAsyncEvents(waitNeedInput, waitOutput bool) {
	if !r.mft.Async() {
		return
	}
	maxWait := 12 * time.Millisecond
	if waitNeedInput {
		maxWait = 60 * time.Millisecond
	}
	deadline := time.Now().Add(maxWait)
	gotOutput := false
	for i := 0; i < 64; i++ {
		evType, err := r.mft.PollEvent()
		if err != nil {
			if r.mft.EventWake() != nil {
				log.Printf("[viewer/win] MFT callback event failed: %v", err)
				r.mftOutputFailed = true
			}
			return
		}
		if evType == 0 {
			needWaitIn := waitNeedInput && r.asyncNeedInput <= 0
			// Don't block waiting for output if newer frames are already queued.
			needWaitOut := waitOutput && !gotOutput && len(r.queue.Frames()) == 0
			if (!needWaitIn && !needWaitOut) || time.Now().After(deadline) {
				return
			}
			wake := r.mft.EventWake()
			delay := time.Until(deadline)
			if wake == nil {
				delay = min(delay, time.Millisecond)
			}
			select {
			case <-r.stopCh:
				return
			case <-wake:
			case <-time.After(delay):
			}
			continue
		}
		switch evType {
		case decoder.TransformNeedInput:
			r.asyncNeedInput++
		case decoder.TransformHaveOutput:
			if r.drainMFTOnce() {
				gotOutput = true
			}
			if r.gpuLost || r.mftOutputFailed {
				return
			}
		}
	}
}

func (r *winRenderer) drainAsyncEvents() {
	r.pumpAsyncEvents(false, false)
	if r.mftOutputFailed {
		r.recoverDecoder(r.mftCodec)
	}
}

func (r *winRenderer) feedMFT(annexB []byte) error {
	if r.mft.Async() {
		r.pumpAsyncEvents(true, false)
		if r.mftOutputFailed {
			return fmt.Errorf("async MFT event delivery failed")
		}
		if r.asyncNeedInput <= 0 {
			return fmt.Errorf("async MFT did not emit METransformNeedInput")
		}
		r.asyncNeedInput--
	}

	return r.mft.Feed(annexB, &r.framePTS, r.drainMFT)
}

func (r *winRenderer) drainMFT() {
	for i := 0; i < 8; i++ {
		if !r.drainMFTOnce() {
			return
		}
	}
}

func (r *winRenderer) drainMFTOnce() bool {
	const maxStreamChanges = 8
	for range maxStreamChanges {
		if r.gpuLost {
			return false
		}
		state, err := r.mft.Drain(r.presentSample)
		if err != nil {
			if r.decodeErrCount < 8 {
				r.decodeErrCount++
				log.Printf("[viewer/win] decoder output: %v", err)
			}
			r.mftOutputFailed = true
			return false
		}
		switch state {
		case decoder.SampleReady:
			return true
		case decoder.NoOutput:
			return false
		case decoder.StreamChanged:
			r.pacer.pending = false
			// One async notification can cover a format change and the sample.
			r.updateOutputDimensions()
		}
	}
	log.Print("[viewer/win] repeated MFT stream changes without a sample")
	r.mftOutputFailed = true
	return false
}

// Count both DXVA textures and system-memory output. Otherwise the startup
// watchdog resets a working software decoder after every 15 input frames.
func (r *winRenderer) presentDecoded(path string, w, h uint32) {
	p := &r.pacer
	p.path, p.w, p.h, p.pending = path, w, h, true
	if r.readyToPresent() {
		r.flushPresentation()
	}
}

func (r *winRenderer) presentSample(sample *wincom.Object) {
	if r.sess != nil && !r.sess.routed().live(r.mftOwner) {
		return
	}
	buf, err := sample.GetObject("GetBufferByIndex", 40, uint32(0))
	if err != nil {
		if r.mftHDR10 {
			r.mftOutputFailed = true
		}
		return
	}
	defer buf.Release()

	// A P010 DXVA surface stays on the GPU all the way to the swap chain.
	if dxgiBuf, err := buf.QueryInterface(&iidIMFDXGIBuffer); err == nil {
		defer dxgiBuf.Release()
		if tex, err := dxgiBuf.GetObject("GetResource", 3, unsafe.Pointer(&iidID3D11Texture2)); err == nil {
			defer tex.Release()
			var subIdx uint32
			if err := dxgiBuf.Invoke("GetSubresourceIndex", 4, unsafe.Pointer(&subIdx)); err != nil && r.mftHDR10 {
				r.mftOutputFailed = true
				return
			}
			var desc d3d11Texture2DDesc
			tex.Call(10, unsafe.Pointer(&desc))
			if desc.Format == 100 && !r.mftHDR10 && desc.Width > 0 && desc.Height > 0 {
				if r.ensureAYUVTexture(desc.Width, desc.Height) == nil {
					box := d3d11Box{Right: desc.Width, Bottom: desc.Height, Back: 1}
					r.dc.Call(46, r.ayuvTex, uint32(0), uint32(0), uint32(0), uint32(0), tex, subIdx, unsafe.Pointer(&box))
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
					r.dc.Call(46, r.nv12Tex, uint32(0), uint32(0), uint32(0), uint32(0), tex, subIdx, unsafe.Pointer(&box))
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

func (r *winRenderer) presentSystemNV12(buf *wincom.Object, w, h uint32) bool {
	if plane, err := buf.QueryInterface(&iidIMF2DBuffer2); err == nil {
		defer plane.Release()
		var start, row0 *byte
		var pitch int32
		var length uint32
		if err := plane.Invoke("Lock2DSize", 10, uint32(1), unsafe.Pointer(&row0), unsafe.Pointer(&pitch),
			unsafe.Pointer(&start), unsafe.Pointer(&length)); err == nil {
			first, base := uintptr(unsafe.Pointer(row0)), uintptr(unsafe.Pointer(start))
			uploaded := false
			if start != nil && row0 != nil && first >= base && first-base < uintptr(length) {
				data := unsafe.Slice(start, int(length))[first-base:]
				uploaded = r.uploadNV12(data, w, h, int(pitch))
			}
			plane.Call(4) // Unlock2D before trying a contiguous copy.
			if uploaded {
				return true
			}
		}
	}
	if plane, err := buf.QueryInterface(&iidIMF2DBuffer); err == nil {
		defer plane.Release()
		var length uint32
		if int32(plane.Call(7, unsafe.Pointer(&length))) >= 0 && length == w*h*3/2 {
			if cap(r.swCopy) < int(length) {
				r.swCopy = make([]byte, int(length))
			}
			data := r.swCopy[:length]
			if int32(plane.Call(8, unsafe.Pointer(&data[0]), length)) >= 0 {
				return r.uploadNV12(data, w, h, int(w))
			}
		}
		return false
	}

	var ptr *byte
	var length uint32
	if err := buf.Invoke("Lock", 3, unsafe.Pointer(&ptr), 0, unsafe.Pointer(&length)); err != nil {
		return false
	}
	defer buf.Call(4)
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

func (r *winRenderer) uploadNV12Plane(texture *wincom.Object, src []byte, width, height, pitch int) bool {
	var mapped struct {
		Data       *byte
		RowPitch   uint32
		DepthPitch uint32
	}
	if int32(r.dc.Call(14, texture, uint32(0), uint32(4), uint32(0), unsafe.Pointer(&mapped))) < 0 {
		return false
	}
	defer r.dc.Call(15, texture, uint32(0))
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
	r.pacer.pending = false
	r.mft.Close()
	r.mft = nil
	r.asyncPollUntil = time.Time{}
	r.swNV12, r.swStride = false, 0
	r.swCopy = nil
	r.presentedCount = 0
	r.asyncNeedInput = 0
}
