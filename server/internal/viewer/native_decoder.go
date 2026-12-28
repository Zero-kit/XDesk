package viewer

import "time"

// VideoOwner identifies the transport activation that delivered a frame.
// A warm relay can resume the same attempt after a direct connection fails.
type VideoOwner struct {
	source  *Session
	attempt *attempt
	epoch   uint64
}

// VideoOwner is sampled in OnVideoFrame before work is handed to the decoder.
func (s *Session) VideoOwner() VideoOwner {
	active := s.routed()
	a := active.attempt.Load()
	if !active.live(a) {
		return VideoOwner{}
	}
	return VideoOwner{active, a, a.videoEpoch.Load()}
}

func (s *Session) ownsVideo(owner VideoOwner) bool {
	return owner.source != nil && s.VideoOwner() == owner
}

func (s *Session) VideoPresentedFor(owner VideoOwner) {
	if s.ownsVideo(owner) {
		owner.source.presentedFor(owner.attempt)
	}
}

// VideoDecoderFailedFor takes the failed frame's actual profile, never the
// most recent preference or the format of a later frame. Never block a
// codec thread on signaling or simultaneous transport promotion.
func (s *Session) VideoDecoderFailedFor(owner VideoOwner, hdr10, avc444 bool) {
	if !s.ownsVideo(owner) {
		return
	}
	active := owner.source
	switch {
	case active.fixedShare.Load():
		if !active.codecRejected.Swap(true) {
			go active.decoderUnavailable()
		}
	case hdr10:
		s.rejectHDR10(owner.attempt)
	case avc444:
		if active.chroma444.Load() {
			go s.rejectNative444(owner)
		}
	default:
		active.modeMu.RLock()
		codec := active.activeCodec
		active.modeMu.RUnlock()
		if codec == "AV1" {
			active.rejectAV1(av1DecoderFailed)
		} else if !active.codecRejected.Swap(true) {
			go active.decoderUnavailable()
		}
	}
}

func (s *Session) rejectNative444(owner VideoOwner) {
	source := owner.source
	if !s.clearNative444(owner) {
		return
	}
	if source.cb.OnChroma444 != nil {
		source.cb.OnChroma444(true, false)
	}
	source.notifyTransientStatus(Localized("解码器不支持 4:4:4，已请求 4:2:0", "Decoder cannot display 4:4:4. Requested 4:2:0."), 3*time.Second)
}

// Release the route lock before calling back into an external UI.
func (s *Session) clearNative444(owner VideoOwner) bool {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	source := owner.source
	if !s.ownsVideo(owner) || source.fixedShare.Load() || !source.chroma444.CompareAndSwap(true, false) {
		return false
	}
	if s != source {
		s.chroma444.Store(false)
	}
	// RTC has already negotiated AVC. WS and QUIC can restore the
	// user's codec in-band without reopening the transport.
	if source.getMode() == "p2p" {
		source.RequestCodec("h264")
	} else {
		source.applyStreamPrefs("", 0, false)
	}
	return true
}
