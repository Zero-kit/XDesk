package hostagent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"xdesk/server/internal/hostagent/encode"
	"xdesk/server/internal/stream"

	"github.com/pion/webrtc/v4/pkg/media"
)

func runNativeGPU(ctx context.Context, track SampleWriter, fps, kbps int) error {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return fmt.Errorf("native GPU requires 64-bit Windows")
	}
	for _, p := range []*syscall.LazyProc{procMFTEnum2, procMFStartup, procManager, procAllocator, procFactory, procD3D11CreateDevice} {
		if e := p.Find(); e != nil {
			return e
		}
	}
	// Run on a dedicated OS thread and exit WITHOUT calling UnlockOSThread so Go destroys
	// the COM/DXGI thread instead of reusing a dirty thread where SetThreadDesktop(Winlogon)
	// would fail with ERROR_BUSY (170).
	errCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		syncInputDesktop()
		hr, _, _ := procCoInitializeEx.Call(0, 0)
		if e := checkHR("CoInitializeEx", hr); e != nil {
			errCh <- e
			return
		}
		defer procCoUninitialize.Call()
		hr, _, _ = procMFStartup.Call(0x00020070, 0)
		if e := checkHR("MFStartup", hr); e != nil {
			errCh <- e
			return
		}
		defer procMFShutdown.Call()
		var resize encode.ResizePlan
		for {
			err := runNativeGPUOnThread(ctx, track, fps, &kbps, &resize)
			if err == errResizeMFT && ctx.Err() == nil {
				continue // reopen D3D surfaces on the same OS thread and GPU pool
			}
			errCh <- err
			return
		}
	}()
	return <-errCh
}

func runNativeGPUOnThread(ctx context.Context, track SampleWriter, fps int, kbps *int, resize *encode.ResizePlan) error {
	g := desktopGPU{resize: resize, hdr10: controls(ctx).hdr10}
	defer g.close()
	if e := g.open(fps, *kbps, controls(ctx).display); e != nil {
		return e
	}
	log.Printf("[capture] DXGI %dx%d (enc %dx%d) adapter=%q LUID=%016x", g.w, g.h, g.encW, g.encH, g.name(), g.desc.LUID)
	if pref := controls(ctx).encoder; !nativeWindowsCapture(pref) && !encode.MatchesVendor(pref, g.desc.Vendor) {
		return fmt.Errorf("desktop GPU does not match preferred vendor")
	}
	ctrl := controls(ctx)
	if mediaD3DEnabled(ctrl) {
		err := g.streamD3D(ctx, track, fps, kbps)
		if err == nil || ctrl.av1 || ctx.Err() != nil {
			return err
		}
		log.Printf("[capture] D3D11 media fallback to MFT: %v", err)
	}
	if ctrl.av1 {
		return fmt.Errorf("AV1 requires another encoder")
	}
	if g.hdr10 {
		return g.tryEncoders(ctx, track, fps, kbps, true)
	}
	if w, ok := track.(CodecAwareSampleWriter); ok && w.PreferHEVC() {
		err := g.tryEncoders(ctx, track, fps, kbps, true)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == errResizeMFT {
			return err
		}
		log.Printf("[capture] native HEVC unavailable: %v", err)
		if _, locked := track.(*rtcWriter); locked {
			return err
		}
	}
	return g.tryEncoders(ctx, track, fps, kbps, false)
}

func mfAttributes() (*comObj, error) {
	var a *comObj
	hr, _, _ := procAttributes.Call(uintptr(unsafe.Pointer(&a)), 1)
	return a, checkHR("MFCreateAttributes", hr)
}

var errResizeMFT = errors.New("reopen D3D capture at a different scale")
var errReconfigureMFT = errors.New("reopen MFT with a lower bitrate cap")

func (g *desktopGPU) tryEncoders(ctx context.Context, track SampleWriter, fps int, kbps *int, hevc bool) error {
	for ctx.Err() == nil {
		err := g.tryEncoderList(ctx, track, fps, kbps, hevc)
		if err != errReconfigureMFT {
			return err
		}
		// Re-enumerate fresh activation objects, retaining the D3D resources.
	}
	return ctx.Err()
}

func (g *desktopGPU) tryEncoderList(ctx context.Context, track SampleWriter, fps int, kbps *int, hevc bool) error {
	attrs, e := mfAttributes()
	if e != nil {
		return e
	}
	defer attrs.release()
	// MFT_ENUM_ADAPTER_LUID is an 8-byte blob, not an integer attribute.
	if e = attrs.invoke("Set adapter LUID", 26, unsafe.Pointer(&mfAdapter), unsafe.Pointer(&g.desc.LUID), 8); e != nil {
		return e
	}
	in := mftRegisterTypeInfo{mfMediaTypeVideo, g.inputFormat()}
	out := mftRegisterTypeInfo{mfMediaTypeVideo, mfVideoFormatH264}
	codec := "H.264"
	if hevc {
		out.GuidSubtype = mfVideoFormatHEVC
		codec = "HEVC"
		if g.hdr10 {
			codec = "HEVC Main10 HDR"
		}
	}
	var list **comObj
	var n uint32
	// MFT_ENUM_FLAG_HARDWARE only. A GUID passed by value is indirect on Win64.
	hr, _, _ := procMFTEnum2.Call(uintptr(unsafe.Pointer(&mfCategoryVideoEncoder)), 4, uintptr(unsafe.Pointer(&in)), uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(attrs)), uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
	if e = checkHR("MFTEnum2", hr); e != nil {
		return e
	}
	if list != nil {
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(list)))
	}
	if n == 0 || list == nil {
		return fmt.Errorf("no %s hardware MFT on %s", codec, g.name())
	}
	candidates := unsafe.Slice(list, n)
	defer func() {
		for _, a := range candidates {
			a.release()
		}
	}()
	for i, a := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e = g.encode(ctx, a, track, fps, kbps, codec, out.GuidSubtype)
		if e == errResizeMFT || e == errReconfigureMFT {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("[capture] hardware MFT %s #%d failed: %v", codec, i, e)
	}
	return e
}

type gpuEncoder struct {
	comScope
	mft, events, pool, api *comObj
	info                   mftOutputStreamInfo
}

func (enc *gpuEncoder) set(key *guid, vt uint16, value uint32) bool {
	if enc.api == nil {
		return false
	}
	v := variantUI4{Vt: vt, Val: value}
	return int32(enc.api.call(9, unsafe.Pointer(key), unsafe.Pointer(&v))) == 0 // ICodecAPI::SetValue
}

// Preserve mean <= peak throughout the transition. The peak is optional on
// CBR-only drivers. A successful peak update alone never confirms the mean.
func (enc *gpuEncoder) retune(old, next int) bool {
	if next == old {
		return true
	}
	if next > old {
		enc.set(&codecApiAVEncCommonMaxBitRate, 19, uint32(next*1500))
	}
	if !enc.set(&codecApiAVEncCommonMeanBitRate, 19, uint32(next*1000)) {
		if next > old {
			enc.set(&codecApiAVEncCommonMaxBitRate, 19, uint32(old*1500))
		}
		return false
	}
	if next < old {
		enc.set(&codecApiAVEncCommonMaxBitRate, 19, uint32(next*1500))
	}
	return true
}

func (enc *gpuEncoder) configure(g *desktopGPU, fps, kbps int, codec guid) error {
	m := enc.mft
	attr, e := m.object("GetAttributes", 8)
	if e != nil {
		return e
	}
	defer attr.release()
	if e = attr.invoke("MF_TRANSFORM_ASYNC_UNLOCK", 21, unsafe.Pointer(&mfUnlock), 1); e != nil {
		return e
	}
	var aware uint32
	if int32(attr.call(7, unsafe.Pointer(&mfAware), unsafe.Pointer(&aware))) < 0 || aware == 0 {
		return fmt.Errorf("encoder lacks D3D11 surface input")
	}
	attr.call(21, unsafe.Pointer(&mfLowLatency), 1)
	if enc.events, e = enc.query(m, &iidEvents); e != nil {
		return e
	}
	if e = m.invoke("MFT_MESSAGE_SET_D3D_MANAGER", 23, 2, g.manager); e != nil {
		return e
	}
	enc.api, _ = enc.query(m, &iidICodecAPI)
	enc.set(&mfLowLatency, 11, 0xffff)
	enc.set(&codecApiAVEncMPVDefaultBP, 19, 0)
	enc.set(&codecApiAVEncMPVGOPSize, 19, nativeGOPFrames(fps, 1))
	if kbps > 0 {
		enc.set(&codecApiAVEncCommonMeanBitRate, 19, uint32(kbps*1000))
		enc.set(&codecApiAVEncCommonMaxBitRate, 19, uint32(kbps*1500))
	}
	profiles := []uint32{100, 77, 66}
	if codec == mfVideoFormatHEVC {
		profiles = []uint32{1}
		if g.hdr10 {
			profiles = []uint32{2}
		} // eAVEncH265VProfile_Main_420_10
	}
	for _, p := range profiles {
		out, err := buildVideoMediaType(codec, int(g.encW), int(g.encH), fps, kbps, p)
		if err != nil {
			return err
		}
		if g.hdr10 {
			if err := describeHDR10(out); err != nil {
				out.release()
				return err
			}
		}
		e = m.invoke("SetOutputType", 16, 0, out, 0)
		out.release()
		if e == nil {
			break
		}
	}
	if e != nil {
		return e
	}
	in, e := buildVideoMediaType(g.inputFormat(), int(g.encW), int(g.encH), fps, 0, 0)
	if e != nil {
		return e
	}
	defer in.release()
	if g.hdr10 {
		if err := describeHDR10(in); err != nil {
			return err
		}
	}
	if e = m.invoke("SetInputType", 15, 0, in, 0); e != nil {
		return e
	}
	if e = m.invoke("GetOutputStreamInfo", 7, 0, unsafe.Pointer(&enc.info)); e != nil {
		return e
	}
	// Let MF recycle input textures only after the async encoder releases them.
	var pool *comObj
	hr, _, _ := procAllocator.Call(uintptr(unsafe.Pointer(&iidAllocator)), uintptr(unsafe.Pointer(&pool)))
	if e = checkHR("MFCreateVideoSampleAllocatorEx", hr); e != nil {
		return e
	}
	enc.pool = enc.keep(pool)
	if e = pool.invoke("SetDirectXManager", 3, g.manager); e != nil {
		return e
	}
	attr2, e := mfAttributes()
	if e != nil {
		return e
	}
	defer attr2.release()
	if e = attr2.invoke("MF_SA_D3D11_BINDFLAGS", 21, unsafe.Pointer(&mfBindFlags), 0x20); e != nil {
		return e
	}
	if e = pool.invoke("InitializeSampleAllocatorEx", 7, 3, 8, attr2, in); e != nil {
		return e
	}
	if e = m.invoke("Begin streaming", 23, 0x10000000, 0); e != nil {
		return e
	}
	return m.invoke("Start stream", 23, 0x10000003, 0)
}

func (enc *gpuEncoder) event() (uint32, error) {
	var ev *comObj
	hr := enc.events.call(3, 1, unsafe.Pointer(&ev)) // MF_EVENT_FLAG_NO_WAIT
	if uint32(hr) == 0xc00d3e80 {
		return 0, nil
	}
	if e := checkHR("GetEvent", hr); e != nil {
		return 0, e
	}
	defer ev.release()
	var kind, status uint32
	if e := ev.invoke("GetType", 33, unsafe.Pointer(&kind)); e != nil {
		return 0, e
	}
	if e := ev.invoke("GetStatus", 35, unsafe.Pointer(&status)); e != nil {
		return 0, e
	}
	return kind, checkHR("MFT event", uintptr(status))
}
func (enc *gpuEncoder) submit(g *desktopGPU, pts, dur int64, force bool) error {
	sample, e := enc.pool.object("AllocateSample", 6)
	if e != nil {
		return e
	}
	defer sample.release()
	if e = g.convert(sample); e != nil {
		return e
	}
	if e = sample.invoke("SetSampleTime", 36, pts); e != nil {
		return e
	}
	if e = sample.invoke("SetSampleDuration", 38, dur); e != nil {
		return e
	}
	if force {
		enc.set(&codecApiAVEncVideoForceKeyFrame, 19, 1)
	}
	return enc.mft.invoke("ProcessInput", 24, 0, sample, 0)
}

func (enc *gpuEncoder) output() ([]byte, error) {
	var out mftOutputDataBuffer
	if enc.info.DwFlags&0x300 == 0 { // neither PROVIDES_SAMPLES nor CAN_PROVIDE_SAMPLES
		var s, b *comObj
		hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&s)))
		if e := checkHR("MFCreateSample", hr); e != nil {
			return nil, e
		}
		out.PSample = s
		defer s.release()
		hr, _, _ = procMFCreateMemoryBuffer.Call(uintptr(max(enc.info.CbSize, 4<<20)), uintptr(unsafe.Pointer(&b)))
		if e := checkHR("MFCreateMemoryBuffer", hr); e != nil {
			return nil, e
		}
		defer b.release()
		if e := s.invoke("AddBuffer", 42, b); e != nil {
			return nil, e
		}
	}
	owned := out.PSample
	var status uint32
	e := enc.mft.invoke("ProcessOutput", 25, 0, 1, unsafe.Pointer(&out), unsafe.Pointer(&status))
	defer out.PEvents.release()
	if out.PSample != owned {
		defer out.PSample.release()
	}
	if e != nil {
		return nil, e
	}
	if out.PSample == nil {
		return nil, fmt.Errorf("empty output sample")
	}
	buf, e := out.PSample.object("ConvertToContiguousBuffer", 41)
	if e != nil {
		return nil, e
	}
	defer buf.release()
	var ptr *byte
	var size uint32
	if e = buf.invoke("Lock bitstream", 3, unsafe.Pointer(&ptr), 0, unsafe.Pointer(&size)); e != nil {
		return nil, e
	}
	defer buf.call(4)
	if ptr == nil || size == 0 || size > stream.MaxVideoFrameSize {
		return nil, fmt.Errorf("invalid bitstream size %d", size)
	}
	return append([]byte(nil), unsafe.Slice(ptr, size)...), nil
}

// Keep capture and event handling on the same MTA thread. Never wait on DXGI
// for a desktop change while an encoded packet is outstanding.
func (g *desktopGPU) encode(ctx context.Context, a *comObj, track SampleWriter, fps int, kbps *int, codec string, subtype guid) error {
	m, e := a.object("ActivateObject", 33, unsafe.Pointer(&iidIMFTransform))
	if e != nil {
		return e
	}
	defer m.release()
	enc := gpuEncoder{mft: m}
	defer enc.close()
	defer a.call(34) // ShutdownObject
	if e = enc.configure(g, fps, *kbps, subtype); e != nil {
		return e
	}
	defer m.call(23, 0x10000001, 0)
	defer m.call(23, 0, 0)
	name := fmt.Sprintf("DXGI + D3D11 + Hardware MFT %s (%s)", codec, g.name())
	writer := observeCapture(ctx, track, name, fps, *kbps, g.rotation, annexBCodec(subtype == mfVideoFormatHEVC))
	var announced atomic.Bool
	meter := captureMeter(ctx)
	meter.supported.Store(true)
	defer meter.supported.Store(false)
	start := time.Now()
	progress := start
	period := time.Second / time.Duration(fps)
	cadence := period
	adaptivePacing := os.Getenv("XDESK_SCENE_PACING") == "1" && os.Getenv("XDESK_RECOVERY_BASELINE") != "1"
	var activity encode.ScenePacing
	type mftEncodedFrame struct {
		data     []byte
		queuedAt time.Time
		duration time.Duration
	}
	isHEVC := subtype == mfVideoFormatHEVC
	output := newEncoderOutputQueue[mftEncodedFrame](meter)
	type submission struct {
		at       time.Time
		duration time.Duration
	}
	submissions := make([]submission, 0, 8)
	sendErrCh := make(chan error, 1)
	sendCtx, sendCancel := context.WithCancel(ctx)
	sendDone := make(chan struct{})
	defer func() { sendCancel(); <-sendDone }()
	go func() {
		defer close(sendDone)
		for {
			select {
			case <-sendCtx.Done():
				return
			case frame := <-output.frames:
				if sendCtx.Err() != nil {
					return
				}
				meter.recordQueue(time.Since(frame.queuedAt))
				sendStart := time.Now()
				if err := writer.WriteSample(media.Sample{Data: frame.data, Duration: frame.duration}); err != nil {
					select {
					case sendErrCh <- err:
					default:
					}
					return
				}
				meter.recordSend(time.Since(sendStart))
				announced.Store(true)
			}
		}
	}()

	var sent time.Time
	var settle desktopSettleTracker
	var ready, pending int
	first := true
	for ctx.Err() == nil {
		select {
		case err := <-sendErrCh:
			return err
		default:
		}
		kind, err := enc.event()
		if err != nil {
			return err
		}
		switch kind {
		case 601:
			ready++ // METransformNeedInput
		case 602: // METransformHaveOutput
			data, err := enc.output()
			if err != nil {
				return err
			}
			isKey := decoderReady(data, isHEVC)
			if first {
				if !isKey {
					return fmt.Errorf("first sample lacks Annex B codec headers or keyframe")
				}
				if g.hdr10 && !stream.HDR10SPS(data) {
					return fmt.Errorf("encoder did not produce Main10 BT.2020 PQ")
				}
				if cw, ok := track.(CodecAwareSampleWriter); ok {
					setActiveVideo(cw, isHEVC, g.hdr10)
				}
				log.Printf("[capture] %s first frame %d bytes in %v", name, len(data), time.Since(start))
				first = false
			}
			duration := period
			if len(submissions) > 0 {
				meter.recordEncode(time.Since(submissions[0].at))
				duration = submissions[0].duration
				submissions = submissions[1:]
			}
			if isKey {
				meter.recordKeyframe(len(data))
			}
			output.push(mftEncodedFrame{data: data, queuedAt: time.Now(), duration: duration}, isKey)
			pending = max(0, pending-1)
			progress = time.Now()
			continue
		}
		now := time.Now()
		if (first || ready == 0 || pending > 0) && now.Sub(progress) > 3*time.Second {
			return fmt.Errorf("hardware MFT stalled (input credits=%d, outstanding=%d)", ready, pending)
		}
		untilFrame := cadence - now.Sub(sent)
		if ready == 0 || untilFrame > 0 {
			if kind == 0 {
				delay := 4 * time.Millisecond // Poll briefly for credits or outstanding output.
				if ready > 0 {
					if pending == 0 {
						delay = untilFrame
					} else {
						delay = min(delay, untilFrame)
					}
				}
				if !waitHostContext(ctx, delay) {
					return ctx.Err()
				}
			}
			continue
		}
		wait := 0
		if pending == 0 {
			wait = 16
		}
		changed, err := g.acquire(wait, g.serial == 0)
		if err != nil {
			return err
		}
		if changed {
			meter.fresh.Add(1)
		}
		if !changed && g.serial == 0 {
			if wait == 0 && !waitHostContext(ctx, 4*time.Millisecond) {
				return ctx.Err()
			}
			continue
		}
		now = time.Now()
		force := output.requestKeyframe(now)
		ctrl := controls(ctx)
		select {
		case <-ctrl.refresh:
			force = true
		default:
		}
		// The first successful write announces the initial profile. Serialize
		// subsequent acknowledgements after it, including on group migration.
		if announced.Load() {
			select {
			case next := <-ctrl.bitrate:
				if next > 0 {
					if enc.retune(*kbps, next) {
						*kbps = next
					} else if mustReconfigureMFT(ctx, *kbps, next) {
						log.Printf("[capture] MFT requires a new media type for %d kbps cap", next)
						*kbps = next
						w, h := encode.ScaledSize(int(g.w), int(g.h), next)
						if w != int(g.encW) || h != int(g.encH) {
							g.resize.Resized(now)
							return errResizeMFT
						}
						g.resize.ResetPending()
						return errReconfigureMFT
					} else {
						log.Printf("[capture] MFT rejected %d kbps, retaining %d kbps", next, *kbps)
					}
					g.resize.Update(now, int(max(g.w, g.h)), int(max(g.encW, g.encH)), next, false)
					state := captureState{Pipeline: name, FPS: fps, Bitrate: *kbps, Rotation: g.rotation, HDR10: g.hdr10, encodedCodec: annexBCodec(isHEVC)}
					if !g.resize.Deadline().IsZero() {
						state.TargetKbps = next
					}
					notifyCapture(ctx, state)
				}
			default:
			}
			hold := false
			if adaptivePacing {
				activity.Observe(now, changed)
				cadence, hold = activity.Cadence(period, int(max(g.encW, g.encH)), g.resize)
			}
			if !hold {
				if next := g.resize.Take(now); next > 0 {
					*kbps = next
					return errResizeMFT
				}
			}
		}
		if !settle.due(sent, now, changed, force) {
			if !waitHostContext(ctx, min(period, 4*time.Millisecond)) {
				return ctx.Err()
			}
			continue
		}
		submitAt := time.Now()
		if err = enc.submit(g, submitAt.Sub(start).Nanoseconds()/100, cadence.Nanoseconds()/100, force); err != nil {
			return err
		}
		if len(submissions) >= 16 {
			submissions = submissions[1:]
		}
		submissions = append(submissions, submission{submitAt, cadence})
		sent = now
		pending++
		ready--
	}
	return ctx.Err()
}
