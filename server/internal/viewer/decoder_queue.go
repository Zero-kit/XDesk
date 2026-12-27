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
	data  []byte
	codec string
	owner *attempt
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
	if s == nil {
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
	waitKey bool
}

func (q *decoderQueue) push(s *Session, data []byte, codec string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var source *Session
	var owner *attempt
	if s != nil {
		source = s.routed()
		owner = source.attempt.Load()
	}
	// Reserve the entire queue for the new route's keyframe and first
	// deltas, even when the old route left fewer than cap(frames) queued.
	switched := q.owner != nil && q.owner != owner
	q.owner = owner
	if switched || q.waitKey || len(q.frames) == cap(q.frames) {
		// Keep the intact prefix (it may contain our only IDR). Once a delta
		// is missing, the following deltas cannot be decoded or usefully queued.
		if !nativeKeyframe(data, codec) {
			q.waitKey = true
			if source != nil {
				source.droppedFrames.Add(1)
			}
			s.requestDecoderKeyframe()
			return
		}
		// A fresh keyframe supersedes the backlog. Don't charge a previous
		// route's queued frames to the newly promoted transport.
	drain:
		for {
			select {
			case old := <-q.frames:
				if source != nil && old.owner == owner {
					source.droppedFrames.Add(1)
				}
			default:
				break drain
			}
		}
		q.waitKey = false
	}
	// Only this producer can grow the queue while mu is held.
	q.frames <- encodedFrame{data: bytes.Clone(data), codec: codec, owner: owner}
}
