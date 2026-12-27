//go:build cgo && (darwin || (linux && !android))

package viewer

import "time"

// Decode callbacks can arrive on a codec-owned thread. Recovery must never
// block that thread on signaling or on a simultaneous transport promotion.
func (s *Session) nativeDecoderFailed(avc444 bool) {
	s.nativeDecoderFailedFor(s.routed(), avc444)
}

func (s *Session) nativeDecoderFailedFor(active *Session, avc444 bool) {
	if avc444 {
		if active.chroma444.Load() {
			go s.rejectNative444(active)
		}
	} else if !active.codecRejected.Swap(true) {
		go active.decoderUnavailable()
	}
}

func (s *Session) rejectNative444(source *Session) {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	if s.routed() != source || source.fixedShare.Load() || !source.chroma444.CompareAndSwap(true, false) {
		return
	}
	if s != source {
		s.chroma444.Store(false)
	}
	// The negotiated codec is still AVC. Change only this session's chroma,
	// preserving the user's saved preference and the live RTC track.
	source.RequestCodec("h264")
	source.notifyTransientStatus(Localized("解码器不支持 4:4:4，已请求 4:2:0", "Decoder cannot display 4:4:4. Requested 4:2:0."), 3*time.Second)
}
