package hostagent

import (
	"context"
	"sync"
	"time"
)

// A peer may already be detached from signaling while its native capture is
// still stopping. Track every generation until its platform teardown returns.
type captureLifetime struct {
	mu      sync.Mutex
	closing bool
	active  map[chan struct{}]context.CancelFunc
}

func (l *captureLifetime) begin(done chan struct{}, cancel context.CancelFunc) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return false
	}
	if l.active == nil {
		l.active = make(map[chan struct{}]context.CancelFunc)
	}
	l.active[done] = cancel
	return true
}

func (l *captureLifetime) end(done chan struct{}) {
	l.mu.Lock()
	delete(l.active, done)
	close(done)
	l.mu.Unlock()
}

func (l *captureLifetime) drain(limit time.Duration) bool {
	l.mu.Lock()
	l.closing = true
	active := l.active
	l.active = nil
	l.mu.Unlock()
	for _, cancel := range active {
		cancel()
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for done := range active {
		select {
		case <-done:
		case <-timer.C:
			return false
		}
	}
	return true
}
