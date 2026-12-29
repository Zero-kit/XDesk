package viewer

import (
	"context"
	"sync/atomic"
)

type nativeInputEvent struct {
	vk         uint16
	down       bool
	generation uint64
	pointer    func(func() bool)
}

// Keys and discrete pointer events share one ordered worker.
// Producers can drop a saturated batch without blocking the Windows hook.
type nativeInputQueue struct {
	events     chan nativeInputEvent
	reset      chan struct{}
	generation atomic.Uint64
}

func newNativeInputQueue(capacity int) *nativeInputQueue {
	return &nativeInputQueue{events: make(chan nativeInputEvent, capacity), reset: make(chan struct{}, 1)}
}

func (q *nativeInputQueue) invalidate() {
	q.generation.Add(1)
}

func (q *nativeInputQueue) enqueue(vk uint16, down bool) bool {
	return q.enqueueEvent(nativeInputEvent{vk: vk, down: down})
}

func (q *nativeInputQueue) enqueueEvent(event nativeInputEvent) bool {
	event.generation = q.generation.Load()
	select {
	case q.events <- event:
		return true
	default:
		q.invalidate()
		select {
		case q.reset <- struct{}{}:
		default:
		}
		return false
	}
}

func (q *nativeInputQueue) run(ctx context.Context, send func(uint16, bool, func() bool), reset func()) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-q.reset:
			reset()
		case event := <-q.events:
			// The reset must precede any new keys following an overflow.
			select {
			case <-q.reset:
				reset()
			default:
			}
			valid := func() bool { return ctx.Err() == nil && q.generation.Load() == event.generation }
			if valid() {
				if event.pointer != nil {
					event.pointer(valid)
				} else {
					send(event.vk, event.down, valid)
				}
			}
		}
	}
}
