package qstream

import "time"

// All fields are protected by streamMu. The original wait survives further
// failed keyframe writes so they cannot restart the retry budget.
type idrRecovery struct {
	request func()
	since   time.Time
	timer   *time.Timer
	step    int
	stats   VideoRecovery
}

// VideoRecovery measures transport writes, not peer decode or presentation.
type VideoRecovery struct {
	Generated, Sent, Waits, Retries, Recovered uint64
	Waiting, LastRecovery, TotalRecovery       time.Duration
}

func (hc *HostConn) VideoRecovery() VideoRecovery {
	hc.streamMu.Lock()
	defer hc.streamMu.Unlock()
	s := hc.recovery.stats
	if hc.awaitingIDR {
		s.Waiting = time.Since(hc.recovery.since)
	}
	return s
}

func (hc *HostConn) SetKeyframeRetry(request func()) {
	hc.streamMu.Lock()
	defer hc.streamMu.Unlock()
	hc.recovery.request = request
}

func (hc *HostConn) beginWaitLocked(now time.Time) {
	if hc.awaitingIDR || hc.ctx.Err() != nil {
		return
	}
	hc.awaitingIDR = true
	r := &hc.recovery
	r.since = now
	r.stats.Waits++
	r.step = 0
	hc.scheduleRetryLocked()
}

func (hc *HostConn) scheduleRetryLocked() {
	r := &hc.recovery
	if r.request == nil || r.step >= 3 {
		return
	}
	generation := r.stats.Waits
	r.timer = time.AfterFunc((500*time.Millisecond)<<r.step, func() { hc.retryIDR(generation) })
}

func (hc *HostConn) retryIDR(generation uint64) {
	hc.streamMu.Lock()
	r := &hc.recovery
	if !hc.awaitingIDR || generation != r.stats.Waits || hc.ctx.Err() != nil || r.request == nil || r.step >= 3 {
		hc.streamMu.Unlock()
		return
	}
	request := r.request
	r.stats.Retries++
	r.step++
	hc.scheduleRetryLocked()
	hc.streamMu.Unlock()
	// Never call into capture while holding the transport lock.
	request()
}

func (hc *HostConn) endWaitLocked(now time.Time, success bool) {
	if !hc.awaitingIDR {
		return
	}
	hc.awaitingIDR = false
	r := &hc.recovery
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if success {
		r.stats.Recovered++
		r.stats.LastRecovery = now.Sub(r.since)
		r.stats.TotalRecovery += r.stats.LastRecovery
	}
}

func (hc *HostConn) VideoSent() uint64 { return hc.videoSent.Load() }
