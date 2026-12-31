package audio

import "sync"

// pcmRing bounds latency between the decoder and an event-driven device.
type pcmRing struct {
	mu   sync.Mutex
	buf  []int16
	r, w int
	used int
}

func newPCMRing(capacity int) *pcmRing {
	return &pcmRing{buf: make([]int16, capacity)}
}

func (r *pcmRing) reset() {
	r.mu.Lock()
	r.r, r.w, r.used = 0, 0, 0
	r.mu.Unlock()
}

func (r *pcmRing) push(samples []int16) {
	if len(samples) == 0 || len(r.buf) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	capN := len(r.buf)
	if len(samples) >= capN {
		samples = samples[len(samples)-capN:]
		r.r, r.w, r.used = 0, 0, 0
	}
	// Keep latency bounded: drop oldest if buffer would overflow.
	if r.used+len(samples) > capN {
		drop := r.used + len(samples) - capN
		r.r = (r.r + drop) % capN
		r.used -= drop
	}
	first := copy(r.buf[r.w:], samples)
	copy(r.buf, samples[first:])
	r.w = (r.w + len(samples)) % capN
	r.used += len(samples)
}

func (r *pcmRing) popInto(dst []int16) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(dst)
	if n > r.used {
		n = r.used
	}
	capN := len(r.buf)
	if n == 0 {
		return 0
	}
	first := copy(dst[:n], r.buf[r.r:])
	copy(dst[first:n], r.buf)
	r.r = (r.r + n) % capN
	r.used -= n
	return n
}
