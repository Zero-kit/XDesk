package inputqueue

import (
	"context"
	"sync/atomic"
)

type event struct {
	vk         uint16
	down       bool
	generation uint64
	pointer    func(func() bool)
}

// Keys and discrete pointer events share one ordered worker.
// Producers can drop a saturated batch without blocking the Windows hook.
type Queue struct {
	events     chan event
	reset      chan struct{}
	generation atomic.Uint64
}

func New(capacity int) *Queue {
	return &Queue{events: make(chan event, capacity), reset: make(chan struct{}, 1)}
}

func (q *Queue) Invalidate() {
	q.generation.Add(1)
}

func (q *Queue) Key(vk uint16, down bool) bool {
	return q.enqueueEvent(event{vk: vk, down: down})
}

// Pointer schedules a discrete pointer event in keyboard order.
func (q *Queue) Pointer(send func(func() bool)) bool {
	if send == nil {
		return false
	}
	return q.enqueueEvent(event{pointer: send})
}

func (q *Queue) enqueueEvent(event event) bool {
	event.generation = q.generation.Load()
	select {
	case q.events <- event:
		return true
	default:
		q.Invalidate()
		select {
		case q.reset <- struct{}{}:
		default:
		}
		return false
	}
}

func (q *Queue) Run(ctx context.Context, send func(uint16, bool, func() bool), reset func()) {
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
