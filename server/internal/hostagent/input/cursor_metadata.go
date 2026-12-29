package input

import (
	"math"
	"sync/atomic"
	"time"
)

// Count movement only after the portal has accepted the input message.
// Absolute button positioning repeats the last sample and is not motion.
type WaylandMotion struct {
	absolute atomic.Uint64
	sequence atomic.Uint32
}

func (m *WaylandMotion) Record(kind byte, x, y float64) {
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
type WaylandFilter struct {
	last                  Observation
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

func (f *WaylandFilter) Observe(s Observation, now time.Time, sequence uint32) Observation {
	moved := f.sequence != sequence
	f.sequence = sequence
	if s.Lost {
		return Observation{CursorSample: CursorSample{CursorShowing: true}, Lost: true}
	}
	if !s.Missing {
		f.missingSince = time.Time{}
	} else if f.missingSince.IsZero() {
		f.missingSince = now
	}
	if s.Bounds.Empty() {
		if f.gapSince.IsZero() {
			f.gapSince = now
		}
		if moved && !f.seenPosition && f.motionWithoutPosition.IsZero() {
			f.motionWithoutPosition = now
		}
		elapsed := now.Sub(f.gapSince)
		if elapsed < cursorMetadataGrace && !f.last.Bounds.Empty() {
			return f.last
		}
		f.armed = false
		f.last = Observation{}
		// No cursor on the selected output is valid. A stream that has
		// stopped supplying the negotiated metadata needs local fallback.
		expired := func(since time.Time) bool { return !since.IsZero() && now.Sub(since) >= cursorMetadataTimeout }
		return Observation{CursorSample: CursorSample{CursorShowing: true}, Lost: expired(f.missingSince) || expired(f.motionWithoutPosition)}
	}
	f.gapSince = time.Time{}
	f.motionWithoutPosition = time.Time{}
	f.seenPosition = true
	hidden := !s.CursorShowing || s.Image.Empty
	if !hidden || moved || (s.Bounds == f.last.Bounds && (s.X != f.last.X || s.Y != f.last.Y)) {
		f.armed = true
	}
	// Strong evidence is a hidden pointer plus actual input. Relative input
	// by itself never locks the mouse, including when a game opens a menu.
	s.unprovenHidden = hidden && !f.armed
	s.hiddenMotion = hidden && moved
	f.last = s
	return s
}

func (m *WaylandMotion) Sequence() uint32 { return m.sequence.Load() }
