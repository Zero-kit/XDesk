package viewer

import (
	"sync"
	"time"

	"xdesk/server/internal/stream"
)

const (
	relativeMouseInterval = 2 * time.Millisecond
	absoluteMouseInterval = 8 * time.Millisecond
	fastMouseInterval     = 4 * time.Millisecond
)

// A mode change invalidates the previous batch. Keep the pending motion here
// rather than in the timer loop so focus loss and view-only can cancel it too.
type mouseMotion struct {
	mu         sync.Mutex
	kind       byte
	pending    bool
	next       time.Time
	dx, dy     int
	x, y       float64
	pointerSeq uint32 // per transport, retained across resets and standby
	fastAbs    bool
}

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
	s.mouse.mu.Lock()
	s.mouse.fastAbs = direct && s.av1.display.Load().targetFPS(fps) >= 90
	s.mouse.mu.Unlock()
}

func (m *mouseMotion) reset() {
	m.mu.Lock()
	m.kind, m.pending = 0, false
	m.mu.Unlock()
}

// Sample under the same lock as the coordinates. Assigning on flush could
// make a queued hover newer than a click that already superseded it.
func (m *mouseMotion) nextPointerLocked() uint32 {
	m.pointerSeq++
	if m.pointerSeq == 0 {
		m.pointerSeq++
	}
	return m.pointerSeq
}

func (m *mouseMotion) positionedButton() uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.kind, m.pending = 0, false
	return m.nextPointerLocked()
}

func relativeStep(dx, dy int) (int, int) {
	return max(-32768, min(32767, dx)), max(-32768, min(32767, dy))
}

// A click can arrive before the 2 ms batch timer. Drain just the sampled
// motion on the button's ordered channel, so the click cannot overtake it.
// The caller holds inputPolicyMu. Raw mouse reports must remain nonblocking
// while the transport writes, and belong to the next batch.
func (s *Session) flushAimBeforeButton() {
	m := &s.mouse
	m.mu.Lock()
	if !m.pending || m.kind != stream.InputBinMouseRel {
		m.mu.Unlock()
		return
	}
	dx, dy := m.dx, m.dy
	m.pending, m.dx, m.dy = false, 0, 0
	m.next = time.Now().Add(relativeMouseInterval)
	m.mu.Unlock()
	for dx != 0 || dy != 0 {
		x, y := relativeStep(dx, dy)
		pkt := stream.EncodeMouseRel(x, y)
		if !s.sendControlRaw(pkt[:]) {
			return
		}
		dx, dy = dx-x, dy-y
	}
}

func (s *Session) SendMouseAbs(nx, ny float64) {
	s.routed().queueMouseMotion(stream.InputBinMouseAbs, nx, ny, 0, 0)
}

func (s *Session) SendMouseRel(dx, dy int) {
	if dx != 0 || dy != 0 {
		s.routed().queueMouseMotion(stream.InputBinMouseRel, 0, 0, dx, dy)
	}
}

func (s *Session) queueMouseMotion(kind byte, x, y float64, dx, dy int) {
	m := &s.mouse
	m.mu.Lock()
	if s.ViewOnly() || s.hidden.Load() {
		m.mu.Unlock()
		return
	}
	changed := m.kind != kind
	wake := changed || !m.pending
	if changed {
		m.kind, m.next = kind, time.Time{}
		m.dx, m.dy = 0, 0
	}
	if kind == stream.InputBinMouseAbs {
		m.nextPointerLocked()
	}
	m.pending = true
	m.x, m.y = x, y
	m.dx += dx
	m.dy += dy
	m.mu.Unlock()
	if wake {
		select {
		case s.mouseWake <- struct{}{}:
		default:
		}
	}
}

// The first report goes out immediately. Subsequent deltas share a window
// measured from the actual send, so a periodic tick cannot split a burst.
func (m *mouseMotion) take(now time.Time) ([]byte, time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.pending {
		return nil, 0
	}
	if now.Before(m.next) {
		return nil, m.next.Sub(now)
	}
	if m.kind == stream.InputBinMouseAbs {
		return m.takeAbsoluteLocked(now), 0
	}
	m.pending = false
	// Preserve motion accumulated during a delayed send, even if more
	// than one signed 16-bit report is required.
	dx, dy := relativeStep(m.dx, m.dy)
	m.dx, m.dy = m.dx-dx, m.dy-dy
	if dx == 0 && dy == 0 {
		return nil, 0
	}
	pkt := stream.EncodeMouseRel(dx, dy)
	m.next = now.Add(relativeMouseInterval)
	if m.dx != 0 || m.dy != 0 {
		m.pending = true
		return pkt[:], relativeMouseInterval
	}
	return pkt[:], 0
}

func (m *mouseMotion) takeAbsoluteLocked(now time.Time) []byte {
	if !m.pending || m.kind != stream.InputBinMouseAbs {
		return nil
	}
	m.pending = false
	interval := absoluteMouseInterval
	if m.fastAbs {
		interval = fastMouseInterval
	}
	m.next = now.Add(interval)
	pkt := stream.EncodeMouseAbs(m.x, m.y, m.pointerSeq)
	return pkt[:]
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
	pkt, wait := s.mouse.take(time.Now())
	if wait > 0 {
		timer.Reset(wait)
	}
	if len(pkt) > 0 && s.routed() == s {
		s.sendInputBinary(pkt)
	}
}
