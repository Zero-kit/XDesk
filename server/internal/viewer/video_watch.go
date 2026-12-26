package viewer

import (
	"sync"
	"time"
)

// Track presentation independently of transport readiness. DDAgrab can be
// silent indefinitely when the desktop is static (dup_frames=0).
type videoWatch struct {
	freezes                                uint64
	frozen                                 time.Duration
	mu                                     sync.Mutex
	last                                   time.Time
	stage                                  int
	presented, demandOnly, pending, failed bool
}

func (w *videoWatch) start(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.last.IsZero() {
		w.last = now
	}
}

// A deliberate pause must not count as a freeze or trigger recovery.
func (w *videoWatch) resume(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.last.IsZero() {
		w.last = now
	}
	w.stage = 0
}

// Resuming a stopped capture must produce a fresh keyframe, including
// when an on-demand desktop was static before the route switch.
func (w *videoWatch) expectFrame(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.last, w.stage = now, 0
	w.pending, w.presented, w.failed = true, false, false
}

func (w *videoWatch) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.freezes, w.frozen = 0, 0
	w.last = time.Time{}
	w.stage = 0
	w.presented = false
	w.demandOnly = false
	w.pending = false
	w.failed = false
}
func (w *videoWatch) packet(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.demandOnly && w.presented && !w.pending {
		w.last = now
	}
	w.pending = true
}

// Count presentation gaps >=250ms only after first display. On demand
// capture, packet() starts the clock when fresh content actually arrives.
func (w *videoWatch) stalled(now time.Time) bool {
	return w.presented && (!w.demandOnly || w.pending) && now.Sub(w.last) >= 250*time.Millisecond
}
func (w *videoWatch) show(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stalled(now) {
		w.freezes++
		w.frozen += now.Sub(w.last)
	}
	clear := !w.presented || w.stage != 0
	w.last = now
	w.stage = 0
	w.presented = true
	w.pending = false
	w.failed = false
	return clear
}
func (w *videoWatch) next(now time.Time) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed || w.last.IsZero() || w.demandOnly && w.presented && !w.pending {
		return 0
	}
	delay := [...]time.Duration{3, 6, 10}
	if w.stage >= len(delay) || now.Sub(w.last) < delay[w.stage]*time.Second {
		return 0
	}
	w.stage++
	return w.stage
}

// VideoPresented acknowledges decoder output from an external renderer.
func (s *Session) VideoPresented() { s.presented() }

func (s *Session) presented() {
	if active := s.routed(); active != s {
		active.presented()
		return
	}
	a := s.attempt.Load()
	if s.live(a) && s.gotFirstFrame.Load() && a.watch.show(time.Now()) {
		if s.cb.OnStatus != nil {
			s.cb.OnStatus("")
		}
		if s.cb.OnVideoPresented != nil {
			s.cb.OnVideoPresented()
		}
	}
}
func (s *Session) watchVideo(now time.Time) {
	if s.hidden.Load() || s.routed() != s || (s.candidateFor != "" && !s.promotedDirect.Load()) {
		return
	}
	a := s.attempt.Load()
	if !s.live(a) {
		return
	}
	action := a.watch.next(now)
	if action == 0 || !s.live(a) {
		return
	}
	switch action {
	case 1:
		s.RequestKeyframe()
	case 2:
		if s.cb.OnStatus != nil {
			s.cb.OnStatus(Localized("画面停滞，正在恢复采集…", "Video stalled. Restarting capture…"))
		}
		s.sendControlPacket(map[string]any{"type": "capture.restart"})
	case 3:
		if s.getMode() != "ws-relay" && !s.gotFirstFrame.Load() {
			s.retryViaRelay.Store(true)
		}
		s.reconnectAttempt(a, Localized("未收到可显示的视频帧，正在重新连接…", "No video frames received. Reconnecting…"))
	}
}
