package viewer

import (
	"time"

	"xdesk/server/internal/stream"
)

const gamepadRetryDelay = 40 * time.Millisecond

type gamepadReport struct {
	state     stream.GamepadState
	seq       uint32
	next      time.Time
	remaining int
}

func gamepadIdle(buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) bool {
	centered := func(v int16) bool { return v >= -2048 && v <= 2048 }
	return buttons == 0 && lt <= 4 && rt <= 4 && centered(lx) && centered(ly) && centered(rx) && centered(ry)
}

func (s *Session) nextGamepadSeq() uint32 {
	s.gamepadSeq++
	if s.gamepadSeq == 0 {
		s.gamepadSeq++
	}
	return s.gamepadSeq
}

func (s *Session) sendGamepadLocked(state stream.GamepadState) {
	if s.cb.OnGamepadRumble != nil && state != (stream.GamepadState{Index: state.Index}) {
		s.feedback.assigned.Or(1 << state.Index)
	}
	r := &s.gamepads[state.Index]
	*r = gamepadReport{state: state, seq: s.nextGamepadSeq()}
	s.sendGamepadReport(r)
	if s.getMode() != "ws-relay" {
		r.next, r.remaining = time.Now().Add(gamepadRetryDelay), 2
		if !s.gamepadPending.Swap(true) {
			select {
			case s.gamepadWake <- struct{}{}:
			default:
			}
		}
	}
}

func (s *Session) sendGamepadReport(r *gamepadReport) {
	packet := r.state.Encode(r.seq)
	s.sendInputBinary(packet[:])
}

func (s *Session) clearGamepadRetries() {
	s.gamepadPending.Store(false)
	s.gamepads = [4]gamepadReport{}
}

func (s *Session) retryGamepads(now time.Time) time.Duration {
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if !s.connected.Load() || s.hidden.Load() || s.ViewOnly() || s.routed() != s {
		// Preserve slot state until releaseInputLocked can send the reliable reset.
		s.gamepadPending.Store(false)
		return 0
	}
	var wait time.Duration
	for i := range s.gamepads {
		r := &s.gamepads[i]
		if r.remaining > 0 && !now.Before(r.next) {
			s.sendGamepadReport(r)
			r.remaining--
			r.next = now.Add(80 * time.Millisecond)
		}
		if r.remaining > 0 && (wait == 0 || r.next.Sub(now) < wait) {
			// Another slot may start a fresh 40 ms retry while this timer
			// is armed. Recheck before that first report can become late.
			wait = min(gamepadRetryDelay, r.next.Sub(now))
		}
	}
	s.gamepadPending.Store(wait > 0)
	return wait
}
