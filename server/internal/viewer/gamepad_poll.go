package viewer

import (
	"time"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/gamepad"
)

func (s *Session) sampleGamepads(p *gamepad.Poller[*attempt], now time.Time) time.Duration {
	active := s.routed()
	var owner *attempt
	if !s.gamepadBlurred.Load() && active.connected.Load() && !active.hidden.Load() && !active.ViewOnly() {
		owner = active.attempt.Load()
	}
	return p.Sample(owner, now, func(state stream.GamepadState, attached bool) {
		if !attached {
			active.detachGamepad(state.Index)
		}
		s.SendGamepadState(state.Index, state.Buttons, state.LT, state.RT, state.LX, state.LY, state.RX, state.RY)
	})
}

func (s *Session) pollGamepads(read gamepad.Reader) {
	p := gamepad.Poller[*attempt]{Read: read}
	interval := gamepad.PollInterval
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-ticker.C:
			if next := s.sampleGamepads(&p, now); next != interval {
				interval = next
				ticker.Reset(interval)
			}
		}
	}
}
