package viewer

import (
	"slices"
	"testing"
	"time"
)

func rumbleSession(t *testing.T) (*Session, *[][3]int) {
	t.Helper()
	var log [][3]int
	s := NewSession(Config{}, Callbacks{OnGamepadRumble: func(i int, a, b uint8) {
		log = append(log, [3]int{i, int(a), int(b)})
	}})
	s.connected.Store(true)
	t.Cleanup(s.Close)
	return s, &log
}

func TestGamepadRumbleStopsOnLossOfControl(t *testing.T) {
	for name, stop := range map[string]func(*Session){
		"hidden":       func(s *Session) { s.SetHidden(true) },
		"view-only":    func(s *Session) { s.SetViewOnly(true) },
		"disconnect":   (*Session).resetAttempt,
		"close":        (*Session).Close,
		"focus loss":   (*Session).ResetInput,
		"unplug":       func(s *Session) { s.detachGamepad(2) },
		"route change": func(s *Session) { NewSession(Config{ParallelDirect: true}, Callbacks{}).resumeNativeRoute(s, false) },
	} {
		t.Run(name, func(t *testing.T) {
			s, log := rumbleSession(t)
			rumble := func() { s.handleControlText([]byte(`{"type":"gp.rumble","i":2,"large":255,"small":99}`)) }
			rumble() // No report from this slot yet.
			s.SendGamepadState(2, 1, 0, 0, 0, 0, 0, 0)
			s.SendGamepadState(2, 0, 0, 0, 0, 0, 0, 0)
			rumble() // Delayed feedback is valid after a button release.
			stop(s)
			rumble() // Ignore a late renewal on a retired slot.
			if !slices.Equal(*log, [][3]int{{2, 255, 99}, {2, 0, 0}}) {
				t.Fatalf("unexpected feedback: %v", *log)
			}
		})
	}
}

func TestGamepadRumbleExpiryIgnoresRenewedAndIdleSlots(t *testing.T) {
	s, log := rumbleSession(t)
	for _, i := range []int{0, 3} {
		s.SendGamepadState(i, 1, 0, 0, 0, 0, 0, 0)
		s.receiveRumble(i, 1, 2)
	}
	s.handleControlText([]byte(`{"type":"gp.rumble","large":10}`))
	s.receiveRumble(-1, 255, 255)
	s.receiveRumble(4, 255, 255)
	s.feedback.mu.Lock()
	defer s.feedback.mu.Unlock()
	now := s.feedback.until[0]
	renewal := now.Add(250 * time.Millisecond)
	s.feedback.until[3] = renewal
	if next := s.expireRumbleLocked(now); next != renewal {
		t.Fatal("renewed motor did not retain its deadline")
	}
	if next := s.expireRumbleLocked(renewal); !next.IsZero() {
		t.Fatal("timer still required with all motors off")
	}
	if !slices.Equal(*log, [][3]int{{0, 1, 2}, {3, 1, 2}, {0, 0, 0}, {3, 0, 0}}) {
		t.Fatalf("unexpected expiry: %v", *log)
	}
}

func TestGamepadExplicitStopAllowsNextEffect(t *testing.T) {
	s, log := rumbleSession(t)
	s.SendGamepadState(1, 1, 0, 0, 0, 0, 0, 0)
	s.receiveRumble(1, 12, 18)
	s.receiveRumble(1, 0, 0)
	s.receiveRumble(1, 0, 0)
	s.receiveRumble(1, 50, 0)
	s.stopRumble()
	if !slices.Equal(*log, [][3]int{{1, 12, 18}, {1, 0, 0}, {1, 50, 0}, {1, 0, 0}}) {
		t.Fatalf("unexpected stop: %v", *log)
	}
}

func TestStaleRumbleTimerCannotExpireReplacement(t *testing.T) {
	s, log := rumbleSession(t)
	fired := make(chan struct{})
	resume := make(chan struct{})
	done := make(chan struct{})
	s.feedback.timerGeneration = 1
	s.feedback.timer = time.AfterFunc(0, func() {
		close(fired)
		<-resume
		s.expireRumble(1)
		close(done)
	})
	<-fired
	defer func() {
		close(resume)
		<-done
	}()
	s.stopRumble() // Stop returns false because the old callback is in flight.
	if s.feedback.timer != nil {
		t.Fatal("stopped session retained its expired timer")
	}
	f := &s.feedback
	f.mu.Lock()
	f.timerGeneration = 2
	replacement := time.AfterFunc(time.Hour, func() {})
	f.timer = replacement
	f.until[0] = time.Now().Add(-time.Second)
	f.mu.Unlock()
	s.expireRumble(1)
	if f.timer != replacement || len(*log) != 0 {
		t.Fatal("old callback consumed the replacement timer or emitted a stop")
	}
	s.expireRumble(2)
	replacement.Stop()
	if f.timer != nil || !slices.Equal(*log, [][3]int{{0, 0, 0}}) {
		t.Fatal("replacement timer did not stop its own expired vibration")
	}
}
