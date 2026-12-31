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

type RelayVideoStats struct {
	Dwell       LatencySummary
	Dropped     uint64
	KeyRequests uint64
}

// RelayVideoQueue protects a single writer's video FIFO. T carries the local
// arrival time because the sender's protocol timestamp uses a different clock.
// The byte counter may be shared with other queues on the same connection.
type RelayVideoQueue[T interface{ RelayVideoInfo() ([]byte, time.Time) }] struct {
	// OnDiscard releases payloads dropped before they reach the consumer.
	// Set it before using the queue. The consumer still owns items it receives.
	OnDiscard   func(T)
	mu          sync.Mutex
	waitKey     atomic.Bool
	requested   bool
	lastRequest time.Time
	newestKey   time.Time
	dwell       LatencyWindow
	dropped     atomic.Uint64
	keyReqs     atomic.Uint64
}

func (q *RelayVideoQueue[T]) Stats() RelayVideoStats {
	return RelayVideoStats{
		Dwell:       q.dwell.Snapshot(),
		Dropped:     q.dropped.Load(),
		KeyRequests: q.keyReqs.Load(),
	}
}

func (q *RelayVideoQueue[T]) discardMessage(msg T) {
	q.dropped.Add(1)
	if q.OnDiscard != nil {
		q.OnDiscard(msg)
	}
}

func (q *RelayVideoQueue[T]) discard(ch chan T, queued *atomic.Int64) {
	for {
		select {
		case msg := <-ch:
			data, _ := msg.RelayVideoInfo()
			queued.Add(-int64(len(data)))
			q.discardMessage(msg)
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
	q.keyReqs.Add(1)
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
		q.dropped.Add(1)
		return true, q.oversize(ch, queued, now, key)
	}
	if !key && q.waitKey.Load() {
		q.dropped.Add(1)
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
	data, _ := msg.RelayVideoInfo()
	complete, disposable := false, false
	if len(data) > RelayVideoHeader {
		if data[1]&RelayFlagAV1 != 0 {
			complete = key && AV1DecoderReady(data[RelayVideoHeader:])
		} else {
			hevc := data[1]&RelayFlagHEVC != 0
			complete = key && DecoderAccessUnitReady(data[RelayVideoHeader:], hevc)
			disposable = !key && AnnexBDroppableNonRef(data[RelayVideoHeader:], hevc)
		}
	}
	return q.PushClassified(ch, queued, msg, key, complete, disposable)
}

// PushClassified queues ciphertext without inspecting any codec payload.
func (q *RelayVideoQueue[T]) PushClassified(ch chan T, queued *atomic.Int64, msg T, key, complete, disposable bool) RelayRefresh {
	data, now := msg.RelayVideoInfo()
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(data) > relayVideoBytes {
		q.discardMessage(msg)
		return q.oversize(ch, queued, now, key)
	}
	if key {
		if complete || len(ch) == cap(ch) {
			q.discard(ch, queued)
			q.newestKey = now
		}
		q.waitKey.Store(false)
	} else if q.waitKey.Load() {
		q.discardMessage(msg)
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
	q.discardMessage(msg)
	if !key && disposable {
		return RelayOK
	}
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
		q.dropped.Add(1)
		return false, RelayOK
	}
	if now.Sub(at) > RelayVideoQueueAge && len(ch) > 0 {
		q.dropped.Add(1)
		q.discard(ch, queued)
		q.waitKey.Store(true)
		return false, q.request(now)
	}
	q.dwell.Record(now.Sub(at))
	return true, RelayOK
}
