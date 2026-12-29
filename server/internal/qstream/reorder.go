package qstream

import (
	"sync"
	"time"
)

const (
	perFrameStreamStep     uint64 = 4 // RFC 9000 server-initiated uni-stream ID step
	perFrameMaxReorder            = 8
	perFrameStreamWindow          = perFrameMaxReorder * perFrameStreamStep
	perFrameReorderTimeout        = 45 * time.Millisecond
)

type reorderedFrame struct {
	id    uint64
	data  []byte
	codec string
	hdr10 bool
	key   bool
}

// frameReorderQueue delivers per-frame QUIC uni-streams in strict encoding
// order (by monotonic QUIC stream ID) with bounded reorder depth and wait time.
// Keyframes preempt older missing/buffered deltas so lost frames never cause
// unbounded head-of-line blocking.
type frameReorderQueue struct {
	mu           sync.Mutex
	initialized  bool
	waitingKey   bool
	nextExpected uint64
	gapSince     time.Time
	pending      map[uint64]reorderedFrame
	timer        *time.Timer
	closed       bool
}

func (q *frameReorderQueue) push(
	f reorderedFrame,
	now time.Time,
	onCancelOlder func(uint64),
	onTimeout func(),
) (deliver []reorderedFrame, expired bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || (q.initialized && f.id < q.nextExpected) {
		return nil, false
	}

	if f.key || (q.initialized && !q.waitingKey && f.id == q.nextExpected) {
		if f.key {
			q.initialized = true
			q.waitingKey = false
			q.discardOlderLocked(f.id)
			delete(q.pending, f.id)
			if onCancelOlder != nil {
				onCancelOlder(f.id)
			}
		}
		q.nextExpected = f.id + perFrameStreamStep
		deliver = q.drainConsecutiveLocked(append(deliver, f))
		// A later gap must get its own full timeout, even after preemption.
		q.resetTimerLocked()
		q.updateGapTimerLocked(now, onTimeout)
		return deliver, false
	}

	// A delta can precede either the initial IDR or a recovery IDR.
	q.storePendingLocked(f)
	if q.waitingKey {
		// Already requested a keyframe. Keep only the newest deltas.
		if len(q.pending) > perFrameMaxReorder {
			q.evictOldestLocked()
		}
		return nil, false
	}
	if len(q.pending) > perFrameMaxReorder {
		q.expireLocked(onCancelOlder)
		return nil, true
	}
	q.updateGapTimerLocked(now, onTimeout)
	return nil, false
}

func (q *frameReorderQueue) flushExpired(now time.Time, onCancelOlder func(uint64)) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.waitingKey || q.gapSince.IsZero() || now.Sub(q.gapSince) < perFrameReorderTimeout {
		return false
	}
	q.expireLocked(onCancelOlder)
	return true
}

func (q *frameReorderQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.resetTimerLocked()
	clear(q.pending)
	q.mu.Unlock()
}

func (q *frameReorderQueue) storePendingLocked(f reorderedFrame) {
	if q.pending == nil {
		q.pending = make(map[uint64]reorderedFrame, perFrameMaxReorder+1)
	}
	q.pending[f.id] = f
}

func (q *frameReorderQueue) evictOldestLocked() {
	var oldest uint64
	first := true
	for id := range q.pending {
		if first || id < oldest {
			oldest = id
			first = false
		}
	}
	if !first {
		delete(q.pending, oldest)
	}
}

func (q *frameReorderQueue) discardOlderLocked(minID uint64) {
	for id := range q.pending {
		if id < minID {
			delete(q.pending, id)
		}
	}
}

func (q *frameReorderQueue) drainConsecutiveLocked(deliver []reorderedFrame) []reorderedFrame {
	for len(q.pending) > 0 {
		next, ok := q.pending[q.nextExpected]
		if !ok {
			break
		}
		delete(q.pending, q.nextExpected)
		deliver = append(deliver, next)
		q.nextExpected += perFrameStreamStep
	}
	return deliver
}

func (q *frameReorderQueue) expireLocked(onCancelOlder func(uint64)) {
	maxID := q.nextExpected
	for id := range q.pending {
		if id > maxID {
			maxID = id
		}
	}
	clear(q.pending)
	q.resetTimerLocked()
	if q.initialized {
		q.waitingKey = true
		q.nextExpected = maxID + perFrameStreamStep
		if onCancelOlder != nil {
			onCancelOlder(q.nextExpected)
		}
	}
}

func (q *frameReorderQueue) resetTimerLocked() {
	q.gapSince = time.Time{}
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
}

func (q *frameReorderQueue) updateGapTimerLocked(now time.Time, onTimeout func()) {
	if len(q.pending) == 0 {
		q.resetTimerLocked()
		return
	}
	if q.gapSince.IsZero() {
		q.gapSince = now
	}
	if onTimeout != nil && q.timer == nil {
		q.timer = time.AfterFunc(perFrameReorderTimeout, onTimeout)
	}
}
