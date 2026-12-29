package viewer

import (
	"sync"
	"time"

	"xdesk/server/internal/stream"
)

// Track presentation independently of transport readiness. DDAgrab can be
// silent indefinitely when the desktop is static (dup_frames=0).
type videoWatch struct {
	freezes                                uint64
	frozen                                 time.Duration
	decodePresent                          stream.LatencyWindow
	mu                                     sync.Mutex
	last, pendingSince                     time.Time
	shown                                  int // consumed by the stats loop
	stage                                  int
	presented, demandOnly, pending, failed bool
	idleRefresh                            bool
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
	if w.pending {
		w.pendingSince = now
	}
	w.stage = 0
}

// Resuming a stopped capture must produce a fresh keyframe, including
// when an on-demand desktop was static before the route switch.
func (w *videoWatch) expectFrame(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.last, w.stage = now, 0
	w.pendingSince = now
	w.pending, w.presented, w.failed = true, false, false
}

func (w *videoWatch) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.freezes, w.frozen, w.shown = 0, 0, 0
	w.decodePresent.Reset()
	w.last, w.pendingSince = time.Time{}, time.Time{}
	w.stage = 0
	w.presented = false
	w.demandOnly = false
	w.idleRefresh = false
	w.pending = false
	w.failed = false
}

func (w *videoWatch) stats(now time.Time) (freezes uint64, frozen time.Duration, decode stream.LatencySummary) {
	w.mu.Lock()
	freezes, frozen = w.freezes, w.frozen
	if gap := w.freezeDuration(now); gap > 0 {
		freezes++
		frozen += gap
	}
	decode = w.decodePresent.Snapshot()
	w.mu.Unlock()
	return freezes, frozen, decode
}
func (w *videoWatch) packet(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.pending {
		w.pendingSince = now
		if w.demandOnly && w.presented {
			w.last = now
		}
	}
	w.pending = true
}

// Measure from the first unpresented frame, never from the last change on a
// static desktop. Further incoming packets must not reset the stall budget.
func (w *videoWatch) decoderStalled(now time.Time, budget time.Duration) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.presented && w.pending && !w.pendingSince.IsZero() && now.Sub(w.pendingSince) >= budget
}

// Only the diagnostic counters allow for ScreenCaptureKit's one-second
// idle refresh. Once a frame arrives, count decoder delay immediately.
// Neither allowance changes the watchdog's recovery deadlines.
func (w *videoWatch) freezeDuration(now time.Time) time.Duration {
	if !w.presented || w.demandOnly && !w.pending {
		return 0
	}
	gap := now.Sub(w.last)
	if w.idleRefresh {
		gap -= time.Second
		if w.pending && !w.pendingSince.IsZero() {
			gap = max(gap, now.Sub(w.pendingSince))
		}
	}
	if gap < 250*time.Millisecond {
		return 0
	}
	return gap
}
func (w *videoWatch) takePresented() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	count := w.shown
	w.shown = 0
	return count
}

func (w *videoWatch) show(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.shown++
	if !w.pendingSince.IsZero() {
		w.decodePresent.Record(now.Sub(w.pendingSince))
	}
	if gap := w.freezeDuration(now); gap > 0 {
		w.freezes++
		w.frozen += gap
	}
	clear := !w.presented || w.stage != 0
	w.last = now
	w.stage = 0
	w.presented = true
	w.pending = false
	w.pendingSince = time.Time{}
	w.failed = false
	return clear
}
func (w *videoWatch) next(now time.Time) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed || w.last.IsZero() || w.demandOnly && w.presented && !w.pending {
		return 0
	}
	if w.stage == 0 && w.presented && w.pending && !w.pendingSince.IsZero() && now.Sub(w.pendingSince) >= 600*time.Millisecond {
		w.stage++
		return w.stage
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
	active := s.routed()
	active.presentedFor(active.attempt.Load())
}

// A decoder may finish work after a different attempt has taken over.
// Only its own output can confirm presentation and retire a warm relay.
func (s *Session) presentedFor(a *attempt) {
	if !s.hidden.Load() && s.live(a) && s.gotFirstFrame.Load() && a.watch.show(time.Now()) {
		if s.cb.OnStatus != nil {
			s.cb.OnStatus("")
		}
		if s.cb.OnVideoPresented != nil {
			s.cb.OnVideoPresented()
		}
		s.maybeProbeAV1(false)
	}
}
func (s *Session) watchVideo(now time.Time) {
	if child := s.routed(); child != s {
		s.checkWarmDirect(child, now)
		return
	}
	if s.hidden.Load() || (s.candidateFor != "" && !s.promotedDirect.Load()) {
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
		s.requestDecoderKeyframe()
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
