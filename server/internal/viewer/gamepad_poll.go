package viewer

import (
	"time"

	"xdesk/server/internal/stream"
)

const (
	gamepadPollInterval = 8 * time.Millisecond
	gamepadScanInterval = 200 * time.Millisecond
)

type gamepadPoller struct {
	read      func(int) (stream.GamepadState, bool)
	owner     *attempt
	nextScan  time.Time
	connected uint8
	last      [4]stream.GamepadState
}

// XInput and GameController have four slots. Poll connected controllers at
// 125 Hz, but only look for newly attached hardware five times a second.
func (p *gamepadPoller) sample(s *Session, now time.Time) time.Duration {
	active := s.routed()
	if s.gamepadBlurred.Load() || !active.connected.Load() || active.hidden.Load() || active.ViewOnly() {
		p.owner = nil
	} else {
		owner := active.attempt.Load()
		resync := p.owner != owner
		p.owner = owner
		scan := p.connected == 0 || resync || !now.Before(p.nextScan)
		if scan {
			p.nextScan = now.Add(gamepadScanInterval)
		}
		for i := range p.last {
			connected := p.connected&(1<<i) != 0
			if !connected && !scan {
				continue
			}
			state, ok := p.read(i)
			if !ok {
				if connected {
					p.connected &^= 1 << i
					p.last[i] = stream.GamepadState{}
					active.detachGamepad(i)
					s.SendGamepadState(i, 0, 0, 0, 0, 0, 0, 0)
				}
				continue
			}
			if resync || !connected || state != p.last[i] {
				p.connected |= 1 << i
				p.last[i] = state
				s.SendGamepadState(i, state.Buttons, state.LT, state.RT, state.LX, state.LY, state.RX, state.RY)
			}
		}
	}
	if p.connected == 0 {
		return gamepadScanInterval
	}
	return gamepadPollInterval
}

func (s *Session) pollGamepads(read func(int) (stream.GamepadState, bool)) {
	p := gamepadPoller{read: read}
	interval := gamepadPollInterval
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-ticker.C:
			if next := p.sample(s, now); next != interval {
				interval = next
				ticker.Reset(interval)
			}
		}
	}
}
