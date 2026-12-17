package viewer

import (
	"sync"
	"time"
)

// Track presentation independently of transport readiness. DDAgrab can be
// silent indefinitely when the desktop is static (dup_frames=0).
type videoWatch struct {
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
func (w *videoWatch) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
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
func (w *videoWatch) show(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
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
func (s *Session) presented() {
	a := s.attempt.Load()
	if s.live(a) && s.gotFirstFrame.Load() && a.watch.show(time.Now()) && s.cb.OnStatus != nil {
		s.cb.OnStatus("")
	}
}
func (s *Session) watchVideo(now time.Time) {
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
			s.cb.OnStatus("画面停滞，正在恢复采集…")
		}
		s.sendControlPacket(map[string]any{"type": "capture.restart"})
	case 3:
		s.reconnectAttempt(a, "未收到可显示的视频帧，正在重新连接…")
	}
}
