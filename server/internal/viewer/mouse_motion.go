package viewer

import "time"

// At 120 Hz an 8 ms batch can consume nearly a whole frame before the
// capture even starts. Spend the extra packets only on fast direct streams.
// An automatic cap may be zero. Prefer the applied capture rate, respecting
// a lower requested rate while a change is still in flight.
func (s *Session) configureMouse() {
	s.prefsMu.Lock()
	fps := s.fpsCap
	s.prefsMu.Unlock()
	s.modeMu.RLock()
	direct := s.transportMode == "quic" || s.transportMode == "p2p" && s.directICE
	if s.hostFPS > 0 && (fps <= 0 || s.hostFPS < fps) {
		fps = s.hostFPS
	}
	s.modeMu.RUnlock()
	s.mouse.SetFast(direct && s.av1.display.Load().targetFPS(fps) >= 90)
}

func (s *Session) acceptsMotion() bool {
	return !s.ViewOnly() && !s.hidden.Load()
}

func (s *Session) SendMouseAbs(nx, ny float64) {
	active := s.routed()
	if active.mouse.Absolute(nx, ny, active.acceptsMotion) {
		active.wakeMouse()
	}
}

func (s *Session) SendMouseRel(dx, dy int) {
	active := s.routed()
	if active.mouse.Relative(dx, dy, active.acceptsMotion) {
		active.wakeMouse()
	}
}

func (s *Session) wakeMouse() {
	select {
	case s.mouseWake <- struct{}{}:
	default:
	}
}

func (s *Session) mouseMoveLoop() {
	// Keep the retry timer dormant until a datagram actually needs it.
	// In particular, an idle viewer no longer wakes 125 times a second.
	retry := time.NewTimer(time.Hour)
	retry.Stop()
	defer retry.Stop()
	timer := time.NewTimer(0)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.gamepadWake:
		case <-retry.C:
		case <-s.mouseWake:
			s.flushMouseMotion(timer)
			continue
		case <-timer.C:
			s.flushMouseMotion(timer)
			continue
		}
		if wait := s.retryGamepads(time.Now()); wait > 0 {
			retry.Reset(wait)
		}
	}
}

func (s *Session) flushMouseMotion(timer *time.Timer) {
	// Serialize the take+send with buttons, resets and route switches.
	// The raw-input callback only uses mouse.mu and remains nonblocking.
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	s.flushInputReleaseLocked()
	pkt, wait := s.mouse.Take(time.Now())
	if wait > 0 {
		timer.Reset(wait)
	}
	if len(pkt) > 0 && s.routed() == s {
		s.sendInputBinary(pkt)
	}
}
