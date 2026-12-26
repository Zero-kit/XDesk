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

// RelayVideoQueue protects a single writer's video FIFO. T carries the local
// arrival time because the sender's protocol timestamp uses a different clock.
// The byte counter may be shared with other queues on the same connection.
type RelayVideoQueue[T interface{ RelayVideoInfo() ([]byte, time.Time) }] struct {
	mu          sync.Mutex
	waitKey     bool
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

// Request at most once per second while a broken reference chain persists.
// Retrying matters when an encoder throttles the first request.
func (q *RelayVideoQueue[T]) request(now time.Time) bool {
	if !q.lastRequest.IsZero() && now.Sub(q.lastRequest) < time.Second {
		return false
	}
	q.lastRequest = now
	return true
}

// Push never blocks on socket I/O. Its result tells the caller to request a
// recovery frame outside the lock. A new random access picture can replace
// the entire unsent reference chain, including a previously queued keyframe.
func (q *RelayVideoQueue[T]) Push(ch chan T, queued *atomic.Int64, msg T, key bool) (refresh bool) {
	data, now := msg.RelayVideoInfo()
	q.mu.Lock()
	defer q.mu.Unlock()
	if key {
		// A bare IDR may depend on parameter sets just queued separately.
		// Keep their original order while the FIFO still has room.
		complete := false
		if len(data) > RelayVideoHeader {
			if data[1]&4 != 0 {
				complete = AV1DecoderReady(data[RelayVideoHeader:])
			} else {
				complete = DecoderAccessUnitReady(data[RelayVideoHeader:], data[1]&2 != 0)
			}
		}
		if complete || len(ch) == cap(ch) {
			q.discard(ch, queued)
			q.newestKey = now
		}
		q.waitKey = false
	} else if q.waitKey {
		return q.request(now)
	}
	n := int64(len(data))
	if queued.Add(n) <= relayVideoBytes {
		select {
		case ch <- msg:
			return false
		default:
		}
	}
	queued.Add(-n)
	q.discard(ch, queued)
	q.waitKey = true
	return q.request(now)
}

// Take releases the selected frame's reservation. A single late frame may be
// the last update to a static desktop. Retain it when nothing follows it.
func (q *RelayVideoQueue[T]) Take(ch chan T, queued *atomic.Int64, msg T, now time.Time) (send, refresh bool) {
	data, at := msg.RelayVideoInfo()
	q.mu.Lock()
	defer q.mu.Unlock()
	queued.Add(-int64(len(data)))
	// A producer may supersede the frame between the channel read and Take.
	if q.waitKey || at.Before(q.newestKey) {
		return false, false
	}
	if now.Sub(at) > RelayVideoQueueAge && len(ch) > 0 {
		q.discard(ch, queued)
		q.waitKey = true
		return false, q.request(now)
	}
	return true, false
}
