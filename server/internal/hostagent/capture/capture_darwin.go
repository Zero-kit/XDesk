//go:build darwin && cgo

package capture

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Metal -framework ScreenCaptureKit -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreGraphics -framework Foundation -framework AppKit -framework AudioToolbox -framework IOKit
#include "capture_darwin.h"
*/
import "C"

import (
	"context"
	"log"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	audioenc "xdesk/server/internal/hostagent/audio"
	"xdesk/server/internal/hostagent/encode"
	"xdesk/server/internal/product"
	"xdesk/server/internal/stream"

	"github.com/pion/webrtc/v4/pkg/media"
)

type macEncodedFrame struct {
	data     []byte
	isHEVC   bool
	isKey    bool
	queuedAt time.Time
}

type macCaptureTarget struct {
	ctx        context.Context
	stopped    chan struct{}
	codecSet   func(bool)
	audioTrack SampleWriter
	audioMu    sync.Mutex
	audioEnc   *audioenc.Packetizer
	audioErrs  atomic.Uint32
	duration   time.Duration
	outputMu   sync.Mutex
	output     encoderOutputQueue[macEncodedFrame]
}

var (
	macCaptureSeq atomic.Uint64

	macCaptureTargets sync.Map // uint64 -> *macCaptureTarget
)

//export xdeskCaptureCancelled
func xdeskCaptureCancelled(h C.uint64_t) C.int {
	if v, ok := macCaptureTargets.Load(uint64(h)); ok && v.(*macCaptureTarget).ctx.Err() == nil {
		return 0
	}
	return 1
}

//export xdeskCaptureStopped
func xdeskCaptureStopped(h C.uint64_t) {
	if v, ok := macCaptureTargets.Load(uint64(h)); ok {
		select {
		case v.(*macCaptureTarget).stopped <- struct{}{}:
		default:
		}
	}
}

//export xdeskFreshFrame
func xdeskFreshFrame(h C.uint64_t) {
	if v, ok := macCaptureTargets.Load(uint64(h)); ok {
		v.(*macCaptureTarget).output.meter.fresh.Add(1)
	}
}

//export xdeskRecordEncodeLatency
func xdeskRecordEncodeLatency(h C.uint64_t, encodeUs C.int64_t) {
	if v, ok := macCaptureTargets.Load(uint64(h)); ok {
		v.(*macCaptureTarget).output.meter.recordEncodeMicros(int64(encodeUs))
	}
}

//export xdeskOnEncodedH264
func xdeskOnEncodedH264(handle C.uint64_t, data unsafe.Pointer, length C.int, isKeyframe C.int, isHEVC C.int) {
	v, ok := macCaptureTargets.Load(uint64(handle))
	if !ok || length <= 0 || data == nil {
		return
	}
	target := v.(*macCaptureTarget)
	if target.ctx.Err() != nil {
		return
	}
	target.output.meter.recordEncoded(1)
	// The callback owns data only until it returns. Avoid copying deltas
	// that cannot be decoded while waiting for a new random access frame.
	target.outputMu.Lock()
	if isKeyframe != 0 || !target.output.waitKey {
		key := isKeyframe != 0
		frame := macEncodedFrame{data: C.GoBytes(data, length), isHEVC: isHEVC != 0, isKey: key, queuedAt: time.Now()}
		if key {
			target.output.meter.recordKeyframe(len(frame.data))
		}
		target.output.push(frame, key && decoderReady(frame.data, frame.isHEVC))
	}
	refresh := target.output.requestKeyframe(time.Now())
	target.outputMu.Unlock()
	if refresh {
		C.xdesk_mac_capture_request_keyframe(handle)
	}
}

//export xdeskAudioFailed
func xdeskAudioFailed(h C.uint64_t) {
	if v, ok := macCaptureTargets.Load(uint64(h)); ok {
		markAudioError(v.(*macCaptureTarget).audioTrack, true)
	}
}

//export xdeskHasAudioTrack
func xdeskHasAudioTrack(handle C.uint64_t) C.int {
	if v, ok := macCaptureTargets.Load(uint64(handle)); ok && v.(*macCaptureTarget).audioTrack != nil {
		return 1
	}
	return 0
}

//export xdeskAudioWanted
func xdeskAudioWanted(handle C.uint64_t) C.int {
	// When Core Audio Process Tap (macOS 14.2+) is active, disable ScreenCaptureKit
	// audio to avoid double-capturing and keep audio independent of video restarts.

	v, ok := macCaptureTargets.Load(uint64(handle))
	if !ok {
		return 0
	}
	t := v.(*macCaptureTarget)
	if t.audioTrack == nil {
		return 0
	}
	if w, ok := t.audioTrack.(audioControl); ok && w.AudioSuppressed() {
		return 0
	}
	return 1
}

//export xdeskOnAudioPCM
func xdeskOnAudioPCM(handle C.uint64_t, data unsafe.Pointer, length C.int) {
	if data == nil || length <= 0 {
		return
	}
	v, ok := macCaptureTargets.Load(uint64(handle))
	if !ok {
		return
	}
	target := v.(*macCaptureTarget)
	if target.audioTrack == nil || target.audioEnc == nil {
		return
	}
	buf := C.GoBytes(data, length)
	target.audioMu.Lock()
	err := target.audioEnc.Push(buf, target.audioTrack)
	target.audioMu.Unlock()
	if err != nil && target.audioErrs.Add(1) <= 5 {
		log.Printf("[audio] macOS Opus push error: %v", err)
	}
}

func CurrentCursorShape() string {
	return C.GoString(C.xdesk_mac_cursor_shape())
}

// StartScreenCapture uses native macOS ScreenCaptureKit + VideoToolbox hardware H.264 on main display.
func StartScreenCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	StartScreenCaptureOnDisplay(ctx, track, nil, 0, fps, bitrateKbps)
}

// StartScreenCaptureOnDisplay captures a specific macOS CGDirectDisplayID (0 = main display) along with native system audio.
func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, audioTrack SampleWriter, displayID uint32, fps int, bitrateKbps int) {
	if fps <= 0 {
		fps = 60
	}
	if bitrateKbps <= 0 {
		bitrateKbps = product.CaptureBitrateKbps
	}

	var resize encode.ResizePlan
	for ctx.Err() == nil && bitrateKbps > 0 {
		bitrateKbps = runMacCapture(ctx, track, audioTrack, displayID, fps, bitrateKbps, &resize)
	}
}

// A resize reuses the transport and audio preferences. Drain the previous
// generation before opening a new ScreenCaptureKit/VideoToolbox session.
func runMacCapture(ctx context.Context, track, audioTrack SampleWriter, displayID uint32, fps, bitrateKbps int, resize *encode.ResizePlan) int {
	markAudioError(audioTrack, false)
	handle := macCaptureSeq.Add(1)
	meter := captureMeter(ctx)
	meter.supported.Store(true)
	ctrl := OptionsFrom(ctx)
	useHEVC := false
	var codecSetter func(bool)
	if cw, ok := track.(interface {
		PreferHEVC() bool
		SetActiveCodec(bool)
	}); ok {
		codecSetter = cw.SetActiveCodec
		if locked, ok := track.(interface{ IsLockedHEVC() bool }); ok && locked.IsLockedHEVC() {
			useHEVC = true
		} else if !ctrl.Chroma444 && cw.PreferHEVC() {
			useHEVC = true
		}
	}
	var audioEnc *audioenc.Packetizer
	if audioTrack != nil {
		var encErr error
		audioEnc, encErr = audioenc.NewPacketizer()
		if encErr != nil {
			log.Printf("[audio] macOS Opus encoder init failed: %v", encErr)
			markAudioError(audioTrack, true)
		}
	}
	target := &macCaptureTarget{
		ctx:        ctx,
		stopped:    make(chan struct{}, 1),
		codecSet:   codecSetter,
		audioTrack: audioTrack,
		audioEnc:   audioEnc,
		duration:   time.Second / time.Duration(fps),
		output:     newEncoderOutputQueue[macEncodedFrame](meter),
	}
	macCaptureTargets.Store(handle, target)
	defer macCaptureTargets.Delete(handle)
	ctx, cancelSender := context.WithCancel(ctx)
	senderDone := make(chan struct{})
	// The next capture generation reuses track and its active codec.
	defer func() { cancelSender(); <-senderDone }()

	// Publish the initial profile and subsequent bitrate acknowledgements from
	// one goroutine. A delayed first write must not overwrite a newer setting.
	firstCodec := make(chan State, 1)
	go func() {
		defer close(senderDone)
		var activeHEVC bool
		writer := confirmedWriter{SampleWriter: track, latch: frameLatch(ctx), confirm: func(data []byte) {
			codec := AnnexBCodec(activeHEVC)
			firstCodec <- State{EncodedCodec: codec, Chroma444: ctrl.Chroma444 && stream.Chroma444SPS(data, codec)}
		}}
		for {
			select {
			case <-ctx.Done():
				return
			case f := <-target.output.frames:
				if ctx.Err() != nil {
					return
				}
				if target.codecSet != nil {
					target.codecSet(f.isHEVC)
				}
				activeHEVC = f.isHEVC
				meter.recordQueue(time.Since(f.queuedAt))
				sendStart := time.Now()
				if err := writer.WriteSample(media.Sample{
					Data:     f.data,
					Duration: target.duration,
				}); err != nil {
					cancelSender()
					return
				}
				meter.recordSend(time.Since(sendStart))
			}
		}
	}()

	chroma444Flag := C.int(0)
	if ctrl.Chroma444 {
		chroma444Flag = 1
	}
	hevcFlag := C.int(0)
	if useHEVC {
		hevcFlag = 1
	}
	var sourceLong C.int
	limit := encode.LongLimit(bitrateKbps, true)
	rc := C.xdesk_mac_capture_start(C.uint64_t(handle), C.uint32_t(displayID), C.int(fps), C.int(bitrateKbps), chroma444Flag, hevcFlag, C.int(limit), C.int(nativeGOPSeconds(2)), &sourceLong)
	encodedLong := min(int(sourceLong), limit) &^ 1
	if rc != 0 {
		if ctx.Err() != nil {
			return 0
		}
		if rc == -10 {
			log.Printf("[capture] macOS native ScreenCaptureKit start failed: no active displays (display may be asleep or locked)")
		} else {
			log.Printf("[capture] macOS native ScreenCaptureKit start failed (code=%d); ensure Screen Recording permission is granted and hardware encoding is available", rc)
		}
		return 0
	}
	if ctrl.RemoteCursor {
		C.xdesk_mac_cursor_toggle(C.uint64_t(handle), 1)
	}

	defer C.xdesk_mac_capture_stop(C.uint64_t(handle))
	var changed <-chan struct{}
	if w, ok := audioTrack.(audioControl); ok {
		changed = w.AudioChanges()
	}
	var bitrate <-chan int
	var timer *time.Timer
	var due <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	state := State{FPS: fps, Bitrate: bitrateKbps, CursorIncluded: ctrl.RemoteCursor}
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-target.stopped:
			cancelSender()
			return 0
		case actual := <-firstCodec:
			state.Chroma444 = actual.Chroma444
			state.EncodedCodec = actual.EncodedCodec
			state.Pipeline = "ScreenCaptureKit + VideoToolbox H.264"
			if actual.EncodedCodec == HEVC {
				state.Pipeline = "ScreenCaptureKit + VideoToolbox HEVC"
			}
			log.Printf("[capture] started native macOS %s (display=%d, chroma444=%v) at %d fps, %d kbps", state.Pipeline, displayID, state.Chroma444, fps, bitrateKbps)
			Notify(ctx, state)
			bitrate = ctrl.Bitrate
		case <-ctrl.Refresh:
			C.xdesk_mac_capture_request_keyframe(C.uint64_t(handle))
		case kbps := <-bitrate:
			if kbps > 0 {
				state.Bitrate = int(C.xdesk_mac_capture_set_bitrate(C.uint64_t(handle), C.int(kbps)))
				Notify(ctx, state)
				resize.Update(time.Now(), int(sourceLong), encodedLong, kbps, true)
				if resize.Deadline().IsZero() {
					due = nil
				} else {
					if timer == nil {
						timer = time.NewTimer(time.Until(resize.Deadline()))
					} else {
						timer.Reset(time.Until(resize.Deadline()))
					}
					due = timer.C
				}
			}
		case <-due:
			if next := resize.Take(time.Now()); next > 0 {
				return next
			}
		case <-changed:
			C.xdesk_mac_audio_toggle(C.uint64_t(handle), xdeskAudioWanted(C.uint64_t(handle)))
		}
	}
}

func DisplayGPU() string {
	var buf [256]C.char
	C.xdesk_mac_gpu(&buf[0], 256)
	return C.GoString(&buf[0])
}

func PrimaryRefreshRate() int { return int(C.xdesk_mac_primary_refresh_rate()) }

func SetVirtualDisplay(enabled bool, width, height, refreshHz int) uint32 {
	en := C.int(0)
	if enabled {
		en = 1
	}
	return uint32(C.xdesk_mac_virtual_display_set(en, C.int(width), C.int(height), C.int(refreshHz)))
}

func DisplayEvents() func()       { C.xdesk_watch_displays(1); return func() { C.xdesk_watch_displays(0) } }
func DisplayEpoch() uint64        { return uint64(C.xdesk_display_epoch()) }
func ListDisplays() []DisplayInfo { ds, _ := DisplaySnapshot(); return ds }
func DisplaySnapshot() ([]DisplayInfo, bool) {
	var raw [16]C.XDeskDisplayInfo
	n := int(C.xdesk_mac_list_displays(&raw[0], 16))
	if n < 0 {
		return nil, false
	}
	out := make([]DisplayInfo, 0, n)
	next := 2
	for i := 0; i < n; i++ {
		nameEN := "Primary display"
		if raw[i].is_virtual != 0 {
			nameEN = "XDesk virtual display"
		} else if raw[i].is_main == 0 {
			nameEN = "Display " + strconv.Itoa(next)
			next++
		}
		out = append(out, DisplayInfo{NameEN: nameEN,
			ID:          uint32(raw[i].id),
			Name:        C.GoString(&raw[i].name[0]),
			Width:       int(raw[i].width),
			Height:      int(raw[i].height),
			RefreshRate: int(raw[i].refresh_rate),
			IsMain:      raw[i].is_main != 0,
			IsVirtual:   raw[i].is_virtual != 0,
		})
	}
	return out, true
}

// RunWithDisplayEvents must run on the locked macOS main thread. AppKit
// dispatches reconfiguration notifications and refreshes the mode cache here.
func RunWithDisplayEvents(run func()) {
	C.xdesk_init_display_events()
	done := make(chan struct{})
	go func() { defer close(done); run() }()
	for {
		select {
		case <-done:
			return
		default:
			C.xdesk_pump_display_events()
		}
	}
}

type audioControl interface {
	AudioSuppressed() bool
	AudioChanges() <-chan struct{}
	SetAudioFailed(bool)
}

func markAudioError(track SampleWriter, failed bool) {
	if w, ok := track.(audioControl); ok {
		w.SetAudioFailed(failed)
	}
}

// ActiveMacCaptures returns the number of native callback registrations
// still in use, including encoders waiting for platform shutdown.
func ActiveMacCaptures() int {
	n := 0
	macCaptureTargets.Range(func(_, _ any) bool { n++; return true })
	return n
}
