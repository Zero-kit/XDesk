package input

// Each transport keeps its own sequence space across standby. pointerMu
// covers both the ordering decision and the complete injection sequence.
type PointerOrder struct {
	latest     uint32
	lastButton uint32
	x, y       float64
}

func newerPointer(seq, previous uint32) bool {
	return seq != 0 && (previous == 0 || int32(seq-previous) > 0)
}

func (p *PointerOrder) Move(seq uint32, x, y float64, position func(float64, float64)) {
	if !newerPointer(seq, p.latest) {
		return
	}
	p.latest, p.x, p.y = seq, x, y
	position(x, y)
}

// Buttons are ordered relative to each other by ctrl-reliable. An input-rt
// report can overtake a button, but must not change where that button acts.
// Returning to the newer position after down recreates the start of a drag;
// after up it moves the free pointer without changing the drop target.
func (p *PointerOrder) Button(seq uint32, x, y float64, position func(float64, float64), apply func()) {
	if !newerPointer(seq, p.lastButton) || seq == p.latest {
		return
	}
	p.lastButton = seq
	if newerPointer(seq, p.latest) {
		p.latest, p.x, p.y = seq, x, y
	}
	position(x, y)
	apply()
	if p.latest != seq && (p.x != x || p.y != y) {
		position(p.x, p.y)
	}
}

// X11 button events and the portal discrete axis use whole notches.
// Keep fractions per peer under pointerMu and cap a single injection burst.
func DiscreteWheel(remainder *int, delta int) int {
	sum := *remainder + delta
	*remainder = sum % 120
	return max(-12, min(12, sum/120)) * 120
}

func (p *PointerOrder) Latest() uint32 { return p.latest }
