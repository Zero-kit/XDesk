package viewer

import (
	"sync"
	"time"
)

type statusPublisher struct {
	mu         sync.Mutex
	deliver    func(string)
	timer      *time.Timer
	generation uint64
	publishing bool
	next       *string
	stopped    bool
}

func (s *Session) notifyTransientStatus(msg string, clearAfter time.Duration) {
	if s.closing.Load() {
		return
	}
	if s.cb.OnNotice != nil {
		s.cb.OnNotice(msg)
		return
	}
	s.publishStatus(msg, clearAfter)
}

func (s *Session) publishStatus(msg string, clearAfter time.Duration) {
	p := &s.status
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.deliver == nil || p.stopped || s.closing.Load() {
		return
	}
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.generation++
	if clearAfter > 0 {
		generation := p.generation
		p.timer = time.AfterFunc(clearAfter, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if !p.stopped && !s.closing.Load() && p.generation == generation {
				p.timer = nil
				if s.gotFirstFrame.Load() {
					p.emitLocked("")
				}
			}
		})
	}
	p.emitLocked(msg)
}

// Keep callbacks ordered without calling application code under the lock.
// If several updates arrive during delivery, only the newest is still relevant.
func (p *statusPublisher) emitLocked(msg string) {
	if p.publishing {
		p.next = &msg
		return
	}
	p.publishing = true
	defer func() { p.publishing = false }()
	for {
		p.mu.Unlock()
		func() {
			defer p.mu.Lock()
			p.deliver(msg)
		}()
		if p.next == nil {
			return
		}
		msg = *p.next
		p.next = nil
	}
}

func (p *statusPublisher) stop() {
	p.finish("")
}

// A status-only consumer must receive the terminal reason after all pending
// transient updates. Serialize it with any callback already in flight.
func (p *statusPublisher) finish(reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return
	}
	p.stopped = true
	p.next = nil
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if reason != "" && p.deliver != nil {
		p.emitLocked(reason)
	}
}
