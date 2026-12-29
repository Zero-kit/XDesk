package inputqueue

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
type Motion struct {
	mu         sync.Mutex
	kind       byte
	pending    bool
	next       time.Time
	dx, dy     int
	x, y       float64
	pointerSeq uint32 // per transport, retained across resets and standby
	fastAbs    bool
}

func (m *Motion) SetFast(fast bool) {
	m.mu.Lock()
	m.fastAbs = fast
	m.mu.Unlock()
}

func (m *Motion) Reset() {
	m.mu.Lock()
	m.kind, m.pending = 0, false
	m.mu.Unlock()
}

// Sample under the same lock as the coordinates. Assigning on flush could
// make a queued hover newer than a click that already superseded it.
func (m *Motion) nextPointerLocked() uint32 {
	m.pointerSeq++
	if m.pointerSeq == 0 {
		m.pointerSeq++
	}
	return m.pointerSeq
}

func (m *Motion) PositionedButton() uint32 {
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
// The caller serializes button sends. Raw input must remain nonblocking
// while the transport writes, and belong to the next batch.
func (m *Motion) DrainAim(send func([]byte) bool) {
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
		if !send(pkt[:]) {
			return
		}
		dx, dy = dx-x, dy-y
	}
}

// Check policy under the same lock as the pending batch so reset and
// enqueue stay ordered with focus changes. The callback must not block.
func (m *Motion) Relative(dx, dy int, allowed func() bool) bool {
	return (dx != 0 || dy != 0) && m.queue(stream.InputBinMouseRel, 0, 0, dx, dy, allowed)
}

func (m *Motion) Absolute(x, y float64, allowed func() bool) bool {
	return m.queue(stream.InputBinMouseAbs, x, y, 0, 0, allowed)
}

// queue reports whether the timer worker needs waking.
func (m *Motion) queue(kind byte, x, y float64, dx, dy int, allowed func() bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !allowed() {
		return false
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
	return wake
}

// TakeAbsolute bypasses the timer for wheel events and leaves relative aim alone.
func (m *Motion) TakeAbsolute(now time.Time) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.takeAbsoluteLocked(now)
}

// The first report goes out immediately. Subsequent deltas share a window
// measured from the actual send, so a periodic tick cannot split a burst.
func (m *Motion) Take(now time.Time) ([]byte, time.Duration) {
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

func (m *Motion) takeAbsoluteLocked(now time.Time) []byte {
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
