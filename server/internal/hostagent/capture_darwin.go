//go:build darwin && cgo

package hostagent

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework ScreenCaptureKit -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreGraphics -framework Foundation -framework AppKit -framework AudioToolbox
#include "capture_darwin.h"
*/
import "C"

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

type macCaptureTarget struct {
	track      *webrtc.TrackLocalStaticSample
	audioTrack *webrtc.TrackLocalStaticSample
	duration   time.Duration
}

var (
	macCaptureSeq          atomic.Uint64
	activeMacCaptureHandle atomic.Uint64
	macCaptureTargets      sync.Map // uint64 -> *macCaptureTarget
)

func RequestScreenKeyframe() {
	if h := activeMacCaptureHandle.Load(); h != 0 {
		C.xdesk_mac_capture_request_keyframe(C.uint64_t(h))
	}
}

//export xdeskOnEncodedH264
func xdeskOnEncodedH264(handle C.uint64_t, data unsafe.Pointer, length C.int, isKeyframe C.int) {
	v, ok := macCaptureTargets.Load(uint64(handle))
	if !ok {
		return
	}
	target := v.(*macCaptureTarget)
	buf := C.GoBytes(data, length)
	_ = target.track.WriteSample(media.Sample{
		Data:     buf,
		Duration: target.duration,
	})
}

//export xdeskOnEncodedOpus
func xdeskOnEncodedOpus(handle C.uint64_t, data unsafe.Pointer, length C.int) {
	v, ok := macCaptureTargets.Load(uint64(handle))
	if !ok {
		return
	}
	target := v.(*macCaptureTarget)
	if target.audioTrack == nil {
		return
	}
	buf := C.GoBytes(data, length)
	_ = target.audioTrack.WriteSample(media.Sample{
		Data:     buf,
		Duration: 20 * time.Millisecond,
	})
}

func CurrentCursorShape() string {
	return C.GoString(C.xdesk_mac_cursor_shape())
}

// StartScreenCapture uses native macOS ScreenCaptureKit + VideoToolbox hardware H.264 on main display.
func StartScreenCapture(ctx context.Context, track *webrtc.TrackLocalStaticSample, fps int, bitrateKbps int) {
	StartScreenCaptureOnDisplay(ctx, track, nil, 0, fps, bitrateKbps)
}

// StartScreenCaptureOnDisplay captures a specific macOS CGDirectDisplayID (0 = main display) along with native system audio.
func StartScreenCaptureOnDisplay(ctx context.Context, track *webrtc.TrackLocalStaticSample, audioTrack *webrtc.TrackLocalStaticSample, displayID uint32, fps int, bitrateKbps int) {
	if fps <= 0 {
		fps = 60
	}
	if bitrateKbps <= 0 {
		bitrateKbps = 8000
	}

	handle := macCaptureSeq.Add(1)
	macCaptureTargets.Store(handle, &macCaptureTarget{
		track:      track,
		audioTrack: audioTrack,
		duration:   time.Second / time.Duration(fps),
	})
	defer macCaptureTargets.Delete(handle)

	rc := C.xdesk_mac_capture_start(C.uint64_t(handle), C.uint32_t(displayID), C.int(fps), C.int(bitrateKbps))
	if rc != 0 {
		log.Printf("[capture] macOS native ScreenCaptureKit start failed (code=%d); ensure Screen Recording permission is granted, trying ffmpeg fallback", rc)
		startFFmpegCapture(ctx, track, fps, bitrateKbps)
		return
	}
	log.Printf("[capture] started native macOS ScreenCaptureKit + VideoToolbox H.264 (display=%d) at %d fps, %d kbps", displayID, fps, bitrateKbps)
	activeMacCaptureHandle.Store(handle)
	defer activeMacCaptureHandle.CompareAndSwap(handle, 0)

	<-ctx.Done()
	C.xdesk_mac_capture_stop(C.uint64_t(handle))
}

func PrimaryRefreshRate() int {
	hz := int(C.xdesk_mac_primary_refresh_rate())
	if hz <= 0 {
		return 60
	}
	return hz
}

func SetVirtualDisplay(enabled bool, width, height, refreshHz int) uint32 {
	en := C.int(0)
	if enabled {
		en = 1
	}
	return uint32(C.xdesk_mac_virtual_display_set(en, C.int(width), C.int(height), C.int(refreshHz)))
}

func ListDisplays() []DisplayInfo {
	var raw [16]C.XDeskDisplayInfo
	n := int(C.xdesk_mac_list_displays(&raw[0], 16))
	out := make([]DisplayInfo, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, DisplayInfo{
			ID:          uint32(raw[i].id),
			Name:        C.GoString(&raw[i].name[0]),
			Width:       int(raw[i].width),
			Height:      int(raw[i].height),
			RefreshRate: int(raw[i].refresh_rate),
			IsMain:      raw[i].is_main != 0,
			IsVirtual:   raw[i].is_virtual != 0,
		})
	}
	return out
}
