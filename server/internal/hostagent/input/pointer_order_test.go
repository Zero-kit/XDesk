package input

import "testing"

func TestPointerButtonFencesLateMoves(t *testing.T) {
	var p PointerOrder
	positions, buttons := 0, 0
	position := func(x, y float64) { positions++ }
	apply := func() { buttons++ }
	p.Button(0, 1, 1, position, apply)
	p.Button(10, .1, .3, position, apply)
	for _, stale := range []uint32{0, 1, 9, 10, 10 + 1<<31, ^uint32(0)} {
		p.Move(stale, 1, 1, position)
	}
	if positions != 1 || buttons != 1 || p.latest != 10 {
		t.Fatalf("stale move crossed button: %+v (%d positions, %d buttons)", p, positions, buttons)
	}
	p.Move(11, 0, 1, position)
	p.Button(12, 0, .5, position, apply)
	p.Move(11, 0, 1, position)
	if positions != 3 || buttons != 2 || p.latest != 12 || p.y != .5 {
		t.Fatal("drop target changed")
	}
}

func TestPointerWarmStandbyKeepsSequenceDomains(t *testing.T) {
	var relay, direct PointerOrder
	positions := 0
	at := func(float64, float64) { positions++ }
	relay.Move(400, 1, 1, at)
	direct.Move(1, 0, 0, at)
	direct.Button(2, .5, .5, at, func() {})
	relay.Move(399, 0, 0, at)
	relay.Button(401, .3, .4, at, func() {})
	if positions != 4 || relay.latest != 401 || direct.latest != 2 {
		t.Fatal("transport sequence domains interfered")
	}
}

func BenchmarkPointerOrder(b *testing.B) {
	var p PointerOrder
	var x float64
	emit := func(v, _ float64) { x = v }
	var seq uint32
	b.ReportAllocs()
	for b.Loop() {
		seq++
		p.Move(seq, .5, .5, emit)
	}
	if x != .5 {
		b.Fatal("no movement")
	}
}

func TestDiscreteWheelRemainder(t *testing.T) {
	var x, y int
	if DiscreteWheel(&x, 20) != 0 || DiscreteWheel(&y, -40) != 0 || DiscreteWheel(&x, 100) != 120 || DiscreteWheel(&y, -210) != -240 || x != 0 || y != -10 {
		t.Fatalf("wheel residues %d %d", x, y)
	}
	if DiscreteWheel(&x, 32767) != 1440 {
		t.Fatal("unbounded wheel burst")
	}
}
