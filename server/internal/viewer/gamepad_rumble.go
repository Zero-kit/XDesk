package viewer

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

const rumbleDuration = 800 * time.Millisecond

// Feedback can arrive after a game releases its last button. Keep ownership
// until reset/unplug, then ignore late packets until a new report is sent.
type gamepadFeedback struct {
	assigned        atomic.Uint32
	mu              sync.Mutex
	until           [4]time.Time
	timer           *time.Timer
	timerGeneration uint64
}

func (s *Session) receiveRumble(index int, large, small uint8) {
	f := &s.feedback
	if index < 0 || index >= len(f.until) || s.cb.OnGamepadRumble == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.assigned.Load()&(1<<index) == 0 || !s.connected.Load() || s.hidden.Load() ||
		s.ViewOnly() || s.routed() != s || s.gamepadBlurred.Load() || (s.ctx != nil && s.ctx.Err() != nil) {
		return
	}
	if large|small == 0 {
		s.stopMotorLocked(index)
		return
	}
	f.until[index] = time.Now().Add(rumbleDuration)
	// XInput has no duration parameter. One timer covers every slot and
	// renewals update only the deadline. Other backends expire on hardware.
	if runtime.GOOS == "windows" && f.timer == nil {
		f.timerGeneration++
		generation := f.timerGeneration
		f.timer = time.AfterFunc(rumbleDuration, func() { s.expireRumble(generation) })
	}
	s.cb.OnGamepadRumble(index, large, small)
}

func (s *Session) stopMotorLocked(index int) {
	if !s.feedback.until[index].IsZero() {
		s.feedback.until[index] = time.Time{}
		s.cb.OnGamepadRumble(index, 0, 0)
	}
}

func (s *Session) expireRumble(generation uint64) {
	f := &s.feedback
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.timer == nil || generation != f.timerGeneration {
		return
	}
	if next := s.expireRumbleLocked(time.Now()); next.IsZero() {
		f.timer = nil
	} else {
		f.timer.Reset(time.Until(next))
	}
}

func (s *Session) expireRumbleLocked(now time.Time) time.Time {
	var next time.Time
	for i, end := range s.feedback.until {
		if !end.After(now) {
			s.stopMotorLocked(i)
		} else if next.IsZero() || end.Before(next) {
			next = end
		}
	}
	return next
}

func (s *Session) detachGamepad(index int) {
	f := &s.feedback
	f.mu.Lock()
	defer f.mu.Unlock()
	f.assigned.And(^(uint32(1) << index))
	s.stopMotorLocked(index)
}

func (s *Session) stopRumble() {
	f := &s.feedback
	f.mu.Lock()
	defer f.mu.Unlock()
	f.assigned.Store(0)
	for i := range f.until {
		s.stopMotorLocked(i)
	}
	if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
}
