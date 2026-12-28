package hostagent

import "time"

// MFT and VideoToolbox must never block their producer on network I/O.
// Serialize push and requestKeyframe on the producer side. The network
// sender only receives frames, so a socket stall never holds a queue lock.
type encoderOutputQueue[T any] struct {
	frames  chan T
	meter   *captureCounters
	waitKey bool
	retryAt time.Time
}

func newEncoderOutputQueue[T any](meter *captureCounters) encoderOutputQueue[T] {
	return encoderOutputQueue[T]{frames: make(chan T, 4), meter: meter}
}

func discardGPUBacklog[T any](ch chan T) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func (q *encoderOutputQueue[T]) push(data T, key bool) {
	if key {
		discardGPUBacklog(q.frames)
		q.waitKey = false
	} else if q.waitKey {
		return
	}
	select {
	case q.frames <- data:
	default:
		// A missing reference makes all following deltas unusable. The
		// sender may still deliver the intact prefix before a new IDR.
		q.waitKey = true
		q.meter.recordOverflow()
	}
}

func (q *encoderOutputQueue[T]) requestKeyframe(now time.Time) bool {
	if !q.waitKey || now.Before(q.retryAt) {
		return false
	}
	q.retryAt = now.Add(300 * time.Millisecond)
	return true
}
