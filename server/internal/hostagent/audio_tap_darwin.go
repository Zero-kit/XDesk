//go:build darwin && cgo

package hostagent

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework CoreAudio -framework AudioToolbox -framework Foundation
#include "audio_tap_darwin.h"
*/
import "C"

import (
	audioenc "xdesk/server/internal/hostagent/audio"

	"context"
	"log"
	"sync"
	"sync/atomic"
	"unsafe"
)

type macTapAudioTarget struct {
	track SampleWriter
	mu    sync.Mutex
	enc   *audioenc.Packetizer
	errs  atomic.Uint32
}

var (
	macTapSeq     atomic.Uint64
	macTapTargets sync.Map // uint64 -> *macTapAudioTarget
	macTapActive  atomic.Int32
	macTapFailed  atomic.Bool
)

// macCoreAudioTapInUse reports whether Core Audio Process Tap is handling
// system audio independently of ScreenCaptureKit (macOS 14.2+).
func macCoreAudioTapInUse() bool {
	return macTapActive.Load() > 0 || (C.xdesk_mac_coreaudio_tap_supported() != 0 && !macTapFailed.Load())
}

//export xdeskOnTapAudioPCM
func xdeskOnTapAudioPCM(handle C.uint64_t, data unsafe.Pointer, length C.int) {
	if data == nil || length <= 0 {
		return
	}
	v, ok := macTapTargets.Load(uint64(handle))
	if !ok {
		return
	}
	target := v.(*macTapAudioTarget)
	if target.track == nil || target.enc == nil {
		return
	}
	buf := C.GoBytes(data, length)
	target.mu.Lock()
	err := target.enc.Push(buf, target.track)
	target.mu.Unlock()
	if err != nil && target.errs.Add(1) <= 5 {
		log.Printf("[audio] macOS Core Audio Tap Opus push error: %v", err)
	}
}

// StartAudioCapture on macOS uses Core Audio Process Tap (macOS 14.2+) so system
// audio is completely decoupled from ScreenCaptureKit video restarts / display switches.
// On macOS 13 (or if tap creation fails), it returns quietly and ScreenCaptureKit audio
// takes over automatically.
func StartAudioCapture(ctx context.Context, track SampleWriter) {
	if C.xdesk_mac_coreaudio_tap_supported() == 0 {
		<-ctx.Done()
		return
	}
	enc, err := audioenc.NewPacketizer()
	if err != nil {
		log.Printf("[audio] macOS Core Audio Tap Opus init failed: %v", err)
		macTapFailed.Store(true)
		<-ctx.Done()
		return
	}
	handle := macTapSeq.Add(1)
	target := &macTapAudioTarget{track: track, enc: enc}
	macTapTargets.Store(handle, target)
	defer macTapTargets.Delete(handle)

	rc := C.xdesk_mac_coreaudio_tap_start(C.uint64_t(handle))
	if rc != 0 {
		log.Printf("[audio] macOS Core Audio Process Tap unavailable (code=%d), falling back to ScreenCaptureKit audio", int(rc))
		macTapFailed.Store(true)
		<-ctx.Done()
		return
	}
	macTapFailed.Store(false)
	macTapActive.Add(1)
	defer macTapActive.Add(-1)
	markAudioError(track, false)
	log.Printf("[audio] macOS Core Audio Process Tap started (48 kHz stereo Opus, decoupled from video)")

	<-ctx.Done()
	C.xdesk_mac_coreaudio_tap_stop(C.uint64_t(handle))
}

func (w sessionAudioWriter) AudioSuppressed() bool {
	return macCoreAudioTapInUse() || w.ps.audioMuted.Load()
}
func (w sessionAudioWriter) AudioChanges() <-chan struct{} { return w.ps.captureAudioChange }
func (w sessionAudioWriter) SetAudioFailed(v bool)         { w.ps.audioFailed.Store(v) }
