package viewer

import (
	"bytes"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

type encodedFrame struct {
	data     []byte
	codec    string
	hdr10    bool
	owner    *attempt
	queuedAt time.Time
}

func nativeKeyframe(data []byte, codec string) bool {
	if codec == "AV1" {
		return stream.AV1DecoderReady(data)
	}
	return qstream.ContainsIDR(data, codec == "H.265")
}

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

type decoderQueue struct {
	mu      sync.Mutex
	frames  chan encodedFrame
	owner   *attempt
	codec   string
	hdr10   bool
	waitKey bool
}

func (q *decoderQueue) push(s *Session, data []byte, codec string, hdr10 bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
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
	// A codec or range change can reset the transform on the same route.
	// Reserve the queue for the new decoder's keyframe and deltas.
	switched := q.codec != "" && (q.owner != owner || q.codec != codec || q.hdr10 != hdr10)
	q.owner, q.codec, q.hdr10 = owner, codec, hdr10
	if switched || q.waitKey || len(q.frames) == cap(q.frames) {
		// Keep the intact prefix (it may contain our only IDR). Once a delta
		// is missing, the following deltas cannot be decoded or usefully queued.
		if !nativeKeyframe(data, codec) {
			q.waitKey = true
			if source != nil {
				source.droppedFrames.Add(1)
				if owner != nil && codec == "AV1" {
					owner.decoderDrops.Add(1)
				}
			}
			s.requestDecoderKeyframe()
			return
		}
		// A fresh keyframe supersedes the backlog. A previous route or
		// decoder's queued frames are not evidence of current overload.
	drain:
		for {
			select {
			case old := <-q.frames:
				if source != nil && old.owner == owner && old.codec == codec && old.hdr10 == hdr10 {
					source.droppedFrames.Add(1)
					if owner != nil && codec == "AV1" {
						owner.decoderDrops.Add(1)
					}
				}
			default:
				break drain
			}
		}
		q.waitKey = false
	}
	// Only this producer can grow the queue while mu is held.
	frame := encodedFrame{data: bytes.Clone(data), codec: codec, hdr10: hdr10, owner: owner}
	if codec == "AV1" {
		frame.queuedAt = time.Now()
	}
	q.frames <- frame
}
