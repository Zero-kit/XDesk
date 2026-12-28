package stream

import (
	"sync"
	"sync/atomic"
	"time"
)

const (
	RelayVideoQueueFrames = 12
	RelayVideoQueueAge    = 65 * time.Millisecond
	RelayQueueBytes       = 16 << 20
	// Keep headroom for control and audio even when a large IDR arrives.
	relayVideoBytes = RelayQueueBytes - (1 << 20)
)

// RelayRefresh separates queue loss from retries for the same missing IDR.
// Only the former is evidence of new transport congestion.
type RelayRefresh uint8

const (
	RelayOK RelayRefresh = iota
	RelayCongested
	RelayRetry
)

// RelayVideoQueue protects a single writer's video FIFO. T carries the local
// arrival time because the sender's protocol timestamp uses a different clock.
// The byte counter may be shared with other queues on the same connection.
type RelayVideoQueue[T interface{ RelayVideoInfo() ([]byte, time.Time) }] struct {
	mu          sync.Mutex
	waitKey     atomic.Bool
	requested   bool
	lastRequest time.Time
	newestKey   time.Time
}

func (q *RelayVideoQueue[T]) discard(ch chan T, queued *atomic.Int64) {
	for {
		select {
		case msg := <-ch:
			data, _ := msg.RelayVideoInfo()
			queued.Add(-int64(len(data)))
		default:
			return
		}
	}
}

// Once a keyframe has repaired the chain, a second gap only needs to
// respect the encoder's 300 ms request limit. Back off retries within a gap.
func (q *RelayVideoQueue[T]) request(now time.Time) RelayRefresh {
	minDelay := 300 * time.Millisecond
	if q.requested {
		minDelay = time.Second
	}
	if !q.lastRequest.IsZero() && now.Sub(q.lastRequest) < minDelay {
		return RelayOK
	}
	q.lastRequest = now
	if q.requested {
		return RelayRetry
	}
	q.requested = true
	return RelayCongested
}

// Skip an unusable sample before allocating its wire buffer. A concurrent
// Take may still detect a stale chain, so Push rechecks under the queue lock.
func (q *RelayVideoQueue[T]) Skip(ch chan T, queued *atomic.Int64, size int, key bool, now time.Time) (bool, RelayRefresh) {
	if size <= relayVideoBytes && (key || !q.waitKey.Load()) {
		return false, RelayOK
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if size > relayVideoBytes {
		return true, q.oversize(ch, queued, now, key)
	}
	if !key && q.waitKey.Load() {
		return true, q.request(now)
	}
	return false, RelayOK
}

// A fresh IDR too large for even an empty queue is new congestion evidence.
// Preserve the control/audio reserve and the ordinary refresh rate limit.
func (q *RelayVideoQueue[T]) oversize(ch chan T, queued *atomic.Int64, now time.Time, key bool) RelayRefresh {
	q.discard(ch, queued)
	q.waitKey.Store(true)
	refresh := q.request(now)
	if key && refresh == RelayRetry {
		return RelayCongested
	}
	return refresh
}

// Push never blocks on socket I/O. Its result tells the caller to request a
// recovery frame outside the lock. A new random access picture can replace
// the entire unsent reference chain, including a previously queued keyframe.
func (q *RelayVideoQueue[T]) Push(ch chan T, queued *atomic.Int64, msg T, key bool) RelayRefresh {
	data, now := msg.RelayVideoInfo()
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(data) > relayVideoBytes {
		return q.oversize(ch, queued, now, key)
	}
	if key {
		// A bare IDR may depend on parameter sets just queued separately.
		// Keep their original order while the FIFO still has room.
		complete := false
		if len(data) > RelayVideoHeader {
			if data[1]&RelayFlagAV1 != 0 {
				complete = AV1DecoderReady(data[RelayVideoHeader:])
			} else {
				complete = DecoderAccessUnitReady(data[RelayVideoHeader:], data[1]&RelayFlagHEVC != 0)
			}
		}
		if complete || len(ch) == cap(ch) {
			q.discard(ch, queued)
			q.newestKey = now
		}
		q.waitKey.Store(false)
	} else if q.waitKey.Load() {
		return q.request(now)
	}
	n := int64(len(data))
	if queued.Add(n) <= relayVideoBytes {
		select {
		case ch <- msg:
			if key {
				q.requested = false
			}
			return RelayOK
		default:
		}
	}
	queued.Add(-n)
	q.discard(ch, queued)
	q.waitKey.Store(true)
	return q.request(now)
}

// Take releases the selected frame's reservation. A single late frame may be
// the last update to a static desktop. Retain it when nothing follows it.
func (q *RelayVideoQueue[T]) Take(ch chan T, queued *atomic.Int64, msg T, now time.Time) (send bool, refresh RelayRefresh) {
	data, at := msg.RelayVideoInfo()
	q.mu.Lock()
	defer q.mu.Unlock()
	queued.Add(-int64(len(data)))
	// A producer may supersede the frame between the channel read and Take.
	if q.waitKey.Load() || at.Before(q.newestKey) {
		return false, RelayOK
	}
	if now.Sub(at) > RelayVideoQueueAge && len(ch) > 0 {
		q.discard(ch, queued)
		q.waitKey.Store(true)
		return false, q.request(now)
	}
	return true, RelayOK
}
