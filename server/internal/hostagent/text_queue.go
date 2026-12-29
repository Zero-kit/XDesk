package hostagent

import "sync"

// All routes inject text into the same system input queue. Keep whole text
// jobs ordered without making the control reader wait for the OS.
type textInjectionQueue struct {
	mu      sync.Mutex
	pending []func()
	running bool
}

const maxPendingTextJobs = 16

func (q *textInjectionQueue) submit(inject func()) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) >= maxPendingTextJobs {
		return false
	}
	q.pending = append(q.pending, inject)
	if !q.running {
		q.running = true
		go q.drain()
	}
	return true
}

func (q *textInjectionQueue) drain() {
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.pending = nil
			q.running = false
			q.mu.Unlock()
			return
		}
		inject := q.pending[0]
		q.pending[0] = nil
		q.pending = q.pending[1:]
		q.mu.Unlock()
		inject()
	}
}
