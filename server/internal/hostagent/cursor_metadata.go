package hostagent

import (
	"math"
	"sync/atomic"
	"time"
)

// Count movement only after the portal has accepted the input message.
// Absolute button positioning repeats the last sample and is not motion.
type waylandPointerMotion struct {
	absolute atomic.Uint64
	sequence atomic.Uint32
}

func (m *waylandPointerMotion) record(kind byte, x, y float64) {
	switch kind {
	case 'R':
		if x == 0 && y == 0 {
			return
		}
	case 'A':
		point := uint64(1)<<32 | uint64(math.Round(x*65535))<<16 | uint64(math.Round(y*65535))
		if prev := m.absolute.Swap(point); prev == 0 || prev == point {
			return
		}
	default:
		return
	}
	m.sequence.Add(1)
}

// A compositor may send cursor-only buffers, frames with no cursor field,
// or an explicit off-output pointer. Preserve a short gap without inferring
// that an unknown sprite means either a lock or an unlocked pointer.
type waylandCursorFilter struct {
	last                  cursorObservation
	gapSince              time.Time
	missingSince          time.Time
	motionWithoutPosition time.Time
	seenPosition          bool
	sequence              uint32
	armed                 bool
}

const (
	cursorMetadataGrace   = 64 * time.Millisecond
	cursorMetadataTimeout = 2 * time.Second
)

func (f *waylandCursorFilter) observe(s cursorObservation, now time.Time, sequence uint32) cursorObservation {
	moved := f.sequence != sequence
	f.sequence = sequence
	if s.cursorLost {
		return cursorObservation{CursorSample: CursorSample{CursorShowing: true}, cursorLost: true}
	}
	if !s.cursorMissing {
		f.missingSince = time.Time{}
	} else if f.missingSince.IsZero() {
		f.missingSince = now
	}
	if s.bounds.Empty() {
		if f.gapSince.IsZero() {
			f.gapSince = now
		}
		if moved && !f.seenPosition && f.motionWithoutPosition.IsZero() {
			f.motionWithoutPosition = now
		}
		elapsed := now.Sub(f.gapSince)
		if elapsed < cursorMetadataGrace && !f.last.bounds.Empty() {
			return f.last
		}
		f.armed = false
		f.last = cursorObservation{}
		// No cursor on the selected output is valid. A stream that has
		// stopped supplying the negotiated metadata needs local fallback.
		expired := func(since time.Time) bool { return !since.IsZero() && now.Sub(since) >= cursorMetadataTimeout }
		return cursorObservation{CursorSample: CursorSample{CursorShowing: true}, cursorLost: expired(f.missingSince) || expired(f.motionWithoutPosition)}
	}
	f.gapSince = time.Time{}
	f.motionWithoutPosition = time.Time{}
	f.seenPosition = true
	hidden := !s.CursorShowing || s.img.Empty
	if !hidden || moved || (s.bounds == f.last.bounds && (s.X != f.last.X || s.Y != f.last.Y)) {
		f.armed = true
	}
	// Strong evidence is a hidden pointer plus actual input. Relative input
	// by itself never locks the mouse, including when a game opens a menu.
	s.unprovenHidden = hidden && !f.armed
	s.hiddenMotion = hidden && moved
	f.last = s
	return s
}
