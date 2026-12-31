package capture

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

	"github.com/pion/webrtc/v4/pkg/media"
	"golang.org/x/sys/windows"

	"xdesk/server/internal/hostagent/encode"
	"xdesk/server/internal/hostagent/retry"
	"xdesk/server/internal/hostagent/winservice"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/wincom"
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
		winservice.SyncInputDesktop()
		hr, _, _ := wincom.InitializeEx.Call(0, 0)
		if e := wincom.CheckHR("CoInitializeEx", hr); e != nil {
			errCh <- e
			return
		}
		defer wincom.Uninitialize.Call()
		hr, _, _ = procMFStartup.Call(0x00020070, 0)
		if e := wincom.CheckHR("MFStartup", hr); e != nil {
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
	g := desktopGPU{resize: resize, hdr10: OptionsFrom(ctx).HDR10}
	defer g.close()
	if e := g.open(ctx, fps, *kbps, OptionsFrom(ctx).Display); e != nil {
		return e
	}
	log.Printf("[capture] DXGI %dx%d (enc %dx%d) adapter=%q LUID=%016x", g.w, g.h, g.encW, g.encH, g.name(), g.desc.LUID)
	if pref := OptionsFrom(ctx).Encoder; !NativeWindows(pref) && !encode.MatchesVendor(pref, g.desc.Vendor) {
		return fmt.Errorf("desktop GPU does not match preferred vendor")
	}
	ctrl := OptionsFrom(ctx)
	if mediaD3DEnabled(ctrl) {
		err := g.streamD3D(ctx, track, fps, kbps)
		if err == nil || ctrl.AV1 || ctx.Err() != nil {
			return err
		}
		log.Printf("[capture] D3D11 media fallback to MFT: %v", err)
	}
	if ctrl.AV1 {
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
		if err == errResizeMFT || errors.Is(err, errDXGIFirstFrame) {
			return err
		}
		log.Printf("[capture] native HEVC attempt ended: %v", err)
		if _, locked := track.(fixedCodecWriter); locked {
			return err
		}
	}
	return g.tryEncoders(ctx, track, fps, kbps, false)
}

func mfAttributes() (*wincom.Object, error) {
	var a *wincom.Object
	hr, _, _ := procAttributes.Call(uintptr(unsafe.Pointer(&a)), 1)
	return a, wincom.CheckHR("MFCreateAttributes", hr)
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
	defer attrs.Release()
	// MFT_ENUM_ADAPTER_LUID is an 8-byte blob, not an integer attribute.
	if e = attrs.Invoke("Set adapter LUID", 26, unsafe.Pointer(&mfAdapter), unsafe.Pointer(&g.desc.LUID), 8); e != nil {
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
	var list **wincom.Object
	var n uint32
	// MFT_ENUM_FLAG_HARDWARE only. A GUID passed by value is indirect on Win64.
	hr, _, _ := procMFTEnum2.Call(uintptr(unsafe.Pointer(&mfCategoryVideoEncoder)), 4, uintptr(unsafe.Pointer(&in)), uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(attrs)), uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
	if e = wincom.CheckHR("MFTEnum2", hr); e != nil {
		return e
	}
	if list != nil {
		defer wincom.TaskMemFree.Call(uintptr(unsafe.Pointer(list)))
	}
	if n == 0 || list == nil {
		return fmt.Errorf("no %s hardware MFT on %s", codec, g.name())
	}
	candidates := unsafe.Slice(list, n)
	defer func() {
		for _, a := range candidates {
			a.Release()
		}
	}()
	for i, a := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e = g.encode(ctx, a, track, fps, kbps, codec, out.GuidSubtype)
		if e == errResizeMFT || e == errReconfigureMFT || errors.Is(e, errDXGIFirstFrame) {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("[capture] DXGI + hardware MFT %s #%d failed: %v", codec, i, e)
	}
	return e
}

type gpuEncoder struct {
	comScope
	mft, events, pool, api *wincom.Object
	info                   mftOutputStreamInfo
}

func (enc *gpuEncoder) set(key *windows.GUID, vt uint16, value uint32) bool {
	if enc.api == nil {
		return false
	}
	v := variantUI4{Vt: vt, Val: value}
	return int32(enc.api.Call(9, unsafe.Pointer(key), unsafe.Pointer(&v))) == 0 // ICodecAPI::SetValue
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

func (enc *gpuEncoder) configure(g *desktopGPU, fps, kbps int, codec windows.GUID) error {
	m := enc.mft
	attr, e := m.GetObject("GetAttributes", 8)
	if e != nil {
		return e
	}
	defer attr.Release()
	if e = attr.Invoke("MF_TRANSFORM_ASYNC_UNLOCK", 21, unsafe.Pointer(&mfUnlock), 1); e != nil {
		return e
	}
	var aware uint32
	if int32(attr.Call(7, unsafe.Pointer(&mfAware), unsafe.Pointer(&aware))) < 0 || aware == 0 {
		return fmt.Errorf("encoder lacks D3D11 surface input")
	}
	attr.Call(21, unsafe.Pointer(&mfLowLatency), 1)
	if enc.events, e = enc.query(m, &iidEvents); e != nil {
		return e
	}
	if e = m.Invoke("MFT_MESSAGE_SET_D3D_MANAGER", 23, 2, g.manager); e != nil {
		return e
	}
	enc.api, _ = enc.query(m, &iidICodecAPI)
	enc.set(&mfLowLatency, 11, 0xffff)
	enc.set(&codecApiAVEncMPVDefaultBP, 19, 0)
	enc.set(&codecApiAVEncMPVGOPSize, 19, nativeGOPFrames(fps, 1))
	if kbps > 0 {
		mode := selectMFTRateMode(g.desc.Vendor, codec == mfVideoFormatH264, func(value uint32) bool {
			return enc.set(&mfRateControlMode, 19, value)
		})
		meanOK := enc.set(&codecApiAVEncCommonMeanBitRate, 19, uint32(kbps*1000))
		peakOK := enc.set(&codecApiAVEncCommonMaxBitRate, 19, uint32(kbps*1500))
		if mode != "" {
			log.Printf("[capture] AMD H.264 MFT mode=%s target_kbps=%d mean_set=%t peak_set=%t", mode, kbps, meanOK, peakOK)
		}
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
		if err := describeVideoColor(out, g.hdr10); err != nil {
			out.Release()
			return err
		}
		e = m.Invoke("SetOutputType", 16, 0, out, 0)
		out.Release()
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
	defer in.Release()
	if err := describeVideoColor(in, g.hdr10); err != nil {
		return err
	}
	if e = m.Invoke("SetInputType", 15, 0, in, 0); e != nil {
		return e
	}
	if e = m.Invoke("GetOutputStreamInfo", 7, 0, unsafe.Pointer(&enc.info)); e != nil {
		return e
	}
	// Let MF recycle input textures only after the async encoder releases them.
	var pool *wincom.Object
	hr, _, _ := procAllocator.Call(uintptr(unsafe.Pointer(&iidAllocator)), uintptr(unsafe.Pointer(&pool)))
	if e = wincom.CheckHR("MFCreateVideoSampleAllocatorEx", hr); e != nil {
		return e
	}
	enc.pool = enc.keep(pool)
	if e = pool.Invoke("SetDirectXManager", 3, g.manager); e != nil {
		return e
	}
	attr2, e := mfAttributes()
	if e != nil {
		return e
	}
	defer attr2.Release()
	if e = attr2.Invoke("MF_SA_D3D11_BINDFLAGS", 21, unsafe.Pointer(&mfBindFlags), 0x20); e != nil {
		return e
	}
	if e = pool.Invoke("InitializeSampleAllocatorEx", 7, 3, 8, attr2, in); e != nil {
		return e
	}
	if e = m.Invoke("Begin streaming", 23, 0x10000000, 0); e != nil {
		return e
	}
	return m.Invoke("Start stream", 23, 0x10000003, 0)
}

func (enc *gpuEncoder) event() (uint32, error) {
	var ev *wincom.Object
	hr := enc.events.Call(3, 1, unsafe.Pointer(&ev)) // MF_EVENT_FLAG_NO_WAIT
	if uint32(hr) == 0xc00d3e80 {
		return 0, nil
	}
	if e := wincom.CheckHR("GetEvent", hr); e != nil {
		return 0, e
	}
	defer ev.Release()
	var kind, status uint32
	if e := ev.Invoke("GetType", 33, unsafe.Pointer(&kind)); e != nil {
		return 0, e
	}
	if e := ev.Invoke("GetStatus", 35, unsafe.Pointer(&status)); e != nil {
		return 0, e
	}
	return kind, wincom.CheckHR("MFT event", uintptr(status))
}
func (enc *gpuEncoder) submit(g *desktopGPU, pts, dur int64, force bool) error {
	sample, e := enc.pool.GetObject("AllocateSample", 6)
	if e != nil {
		return e
	}
	defer sample.Release()
	if e = g.convert(sample); e != nil {
		return e
	}
	if e = sample.Invoke("SetSampleTime", 36, pts); e != nil {
		return e
	}
	if e = sample.Invoke("SetSampleDuration", 38, dur); e != nil {
		return e
	}
	if force {
		enc.set(&codecApiAVEncVideoForceKeyFrame, 19, 1)
	}
	return enc.mft.Invoke("ProcessInput", 24, 0, sample, 0)
}

func (enc *gpuEncoder) output() ([]byte, error) {
	var out mftOutputDataBuffer
	if enc.info.DwFlags&0x300 == 0 { // neither PROVIDES_SAMPLES nor CAN_PROVIDE_SAMPLES
		var s, b *wincom.Object
		hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&s)))
		if e := wincom.CheckHR("MFCreateSample", hr); e != nil {
			return nil, e
		}
		out.PSample = s
		defer s.Release()
		hr, _, _ = procMFCreateMemoryBuffer.Call(uintptr(max(enc.info.CbSize, 4<<20)), uintptr(unsafe.Pointer(&b)))
		if e := wincom.CheckHR("MFCreateMemoryBuffer", hr); e != nil {
			return nil, e
		}
		defer b.Release()
		if e := s.Invoke("AddBuffer", 42, b); e != nil {
			return nil, e
		}
	}
	owned := out.PSample
	var status uint32
	e := enc.mft.Invoke("ProcessOutput", 25, 0, 1, unsafe.Pointer(&out), unsafe.Pointer(&status))
	defer out.PEvents.Release()
	if out.PSample != owned {
		defer out.PSample.Release()
	}
	if e != nil {
		return nil, e
	}
	if out.PSample == nil {
		return nil, fmt.Errorf("empty output sample")
	}
	buf, e := out.PSample.GetObject("ConvertToContiguousBuffer", 41)
	if e != nil {
		return nil, e
	}
	defer buf.Release()
	var ptr *byte
	var size uint32
	if e = buf.Invoke("Lock bitstream", 3, unsafe.Pointer(&ptr), 0, unsafe.Pointer(&size)); e != nil {
		return nil, e
	}
	defer buf.Call(4)
	if ptr == nil || size == 0 || size > stream.MaxVideoFrameSize {
		return nil, fmt.Errorf("invalid bitstream size %d", size)
	}
	return append([]byte(nil), unsafe.Slice(ptr, size)...), nil
}

// Keep capture and event handling on the same MTA thread. Never wait on DXGI
// for a desktop change while an encoded packet is outstanding.
func (g *desktopGPU) encode(ctx context.Context, a *wincom.Object, track SampleWriter, fps int, kbps *int, codec string, subtype windows.GUID) error {
	m, e := a.GetObject("ActivateObject", 33, unsafe.Pointer(&iidIMFTransform))
	if e != nil {
		return e
	}
	defer m.Release()
	enc := gpuEncoder{mft: m}
	defer enc.close()
	defer a.Call(34) // ShutdownObject
	if e = enc.configure(g, fps, *kbps, subtype); e != nil {
		return e
	}
	defer m.Call(23, 0x10000001, 0)
	defer m.Call(23, 0, 0)
	name := fmt.Sprintf("DXGI + D3D11 + Hardware MFT %s (%s)", codec, g.name())
	writer := Observe(ctx, track, name, fps, *kbps, g.rotation, AnnexBCodec(subtype == mfVideoFormatHEVC))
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
	var ready, pending, firstFrameTimeouts int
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
			if isKey && !g.hdr10 {
				// The MFT may accept MFVideoTransFunc_sRGB yet emit BT.709.
				// The encoded sample is still exclusively owned here.
				stream.MarkDesktopSRGB(data, isHEVC)
			}
			if first {
				if !isKey {
					return fmt.Errorf("first sample lacks Annex B codec headers or keyframe")
				}
				if g.hdr10 && !stream.HDR10SPS(data) {
					return fmt.Errorf("encoder did not produce Main10 BT.2020 PQ")
				}
				if cw, ok := track.(CodecAwareSampleWriter); ok {
					SetActiveVideo(cw, isHEVC, g.hdr10)
				}
				log.Printf("[capture] %s first frame %d bytes in %v", name, len(data), time.Since(start))
				first = false
			}
			if len(data) > 0 {
				meter.recordEncoded(1)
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
		if err := mftWatchdog(now.Sub(progress), first, ready, pending, firstFrameTimeouts); err != nil {
			return err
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
				if !retry.Wait(ctx, delay) {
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
			// Before the first surface, acquire only skips DXGI_ERROR_WAIT_TIMEOUT.
			firstFrameTimeouts++
			if wait == 0 && !retry.Wait(ctx, 4*time.Millisecond) {
				return ctx.Err()
			}
			continue
		}
		now = time.Now()
		force := output.requestKeyframe(now)
		ctrl := OptionsFrom(ctx)
		select {
		case <-ctrl.Refresh:
			force = true
		default:
		}
		// The first successful write announces the initial profile. Serialize
		// subsequent acknowledgements after it, including on group migration.
		if announced.Load() {
			select {
			case next := <-ctrl.Bitrate:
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
					state := State{Pipeline: name, FPS: fps, Bitrate: *kbps, Rotation: g.rotation, HDR10: g.hdr10, EncodedCodec: AnnexBCodec(isHEVC)}
					if !g.resize.Deadline().IsZero() {
						state.TargetKbps = next
					}
					Notify(ctx, state)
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
			if !retry.Wait(ctx, min(period, 4*time.Millisecond)) {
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
