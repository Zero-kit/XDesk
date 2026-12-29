package viewer

import (
	"sync/atomic"
	"time"

	"xdesk/server/internal/viewer/decoder"
)

// A decoder can request a refresh both from the receive callback and from
// its render thread. Never wait on a congested control stream from either.
type decoderRefresh struct {
	busy  atomic.Bool
	owner *attempt
	last  time.Time
}

func (s *Session) requestDecoderKeyframe() {
	if s == nil || s.hidden.Load() {
		return
	}
	r := &s.decoderRefresh
	if !r.busy.CompareAndSwap(false, true) {
		return
	}
	source := s.routed()
	a := source.attempt.Load()
	if !source.live(a) || r.owner == a && time.Since(r.last) < 350*time.Millisecond {
		r.busy.Store(false)
		return
	}
	r.owner, r.last = a, time.Now()
	// At most one write in flight. Use the normal ordered control writer.
	go func() {
		defer r.busy.Store(false)
		if s.routed() == source && source.live(a) {
			source.RequestKeyframe()
		}
	}()
}

func (s *Session) enqueueVideo(q *decoder.Queue[*attempt], data []byte, codec string, hdr10 bool) {
	hdr10 = hdr10 && codec == "H.265"
	var source *Session
	var owner *attempt
	if s != nil {
		source = s.routed()
		owner = source.attempt.Load()
		if hdr10 && (!source.cfg.HDR10 || s.hdr10Rejected.Load()) {
			// A newly promoted connection may already be sending Main10.
			// Request SDR once on this route before discarding its frames.
			s.rejectHDR10(owner)
			return
		}
	}
	dropped, refresh := q.Push(owner, data, codec, hdr10)
	if source != nil && dropped > 0 {
		source.droppedFrames.Add(dropped)
		if owner != nil && codec == "AV1" {
			owner.decoderDrops.Add(dropped)
		}
	}
	if refresh {
		s.requestDecoderKeyframe()
	}
}
