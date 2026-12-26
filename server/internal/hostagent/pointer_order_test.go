package hostagent

import (
	"slices"
	"testing"

	"xdesk/server/internal/stream"
)

func TestPointerCrossChannelDrag(t *testing.T) {
	type event struct {
		x, y float64
		held bool
	}
	for _, tt := range []struct {
		name  string
		first uint32
	}{
		{"normal", 2},
		{"wrap", ^uint32(0) - 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			peer := &peerSession{rootCtx: t.Context()}
			var events []event
			var current event
			position := func(x, y float64) {
				current.x, current.y = x, y
				events = append(events, current)
			}
			held := heldInputs{send: func(_ heldControl, down bool) {
				current.held = down
				events = append(events, current)
			}}
			next := func(seq uint32) uint32 {
				seq++
				if seq == 0 {
					return 1
				}
				return seq
			}
			move := func(seq uint32, x, y float64) {
				packet := stream.EncodeMouseAbs(x, y, seq)
				m, ok := stream.DecodeBinaryInput(packet[:])
				if !ok {
					t.Fatal("invalid movement")
				}
				peer.pointer.move(m.PointerSeq, m.X, m.Y, position)
			}
			button := func(seq uint32, x, y float64, down bool) {
				peer.pointer.button(seq, x, y, position, func() { held.set(peer, heldControl{button: 0}, down) })
			}
			press := tt.first
			drag := next(press)
			release := next(drag)
			hover := next(release)
			move(drag, 1, 0) // datagram overtakes down
			button(press, 0, 0, true)
			button(press, 0, 0, true) // duplicate must not move or click
			move(press-1, 0, 1)       // stale pre-click datagram
			move(drag, 1, 1)          // duplicate
			move(hover, 1, 1)         // datagram overtakes up
			button(release, 0, 1, false)
			button(release, 0, 1, false)
			button(press, 0, 0, true)
			move(drag, 1, 0)
			want := []event{
				{1, 0, false}, {0, 0, false}, {0, 0, true}, {1, 0, true},
				{1, 1, true}, {0, 1, true}, {0, 1, false}, {1, 1, false},
			}
			if !slices.Equal(events, want) || len(held.owners) > 0 || peer.pointer.latest != hover {
				t.Fatalf("lost target or repeated action: got %v want %v", events, want)
			}
		})
	}
}

func TestPointerButtonFencesLateMoves(t *testing.T) {
	var p pointerOrder
	positions, buttons := 0, 0
	position := func(x, y float64) { positions++ }
	apply := func() { buttons++ }
	p.button(0, 1, 1, position, apply)
	p.button(10, .1, .3, position, apply)
	for _, stale := range []uint32{0, 1, 9, 10, 10 + 1<<31, ^uint32(0)} {
		p.move(stale, 1, 1, position)
	}
	if positions != 1 || buttons != 1 || p.latest != 10 {
		t.Fatalf("stale move crossed button: %+v (%d positions, %d buttons)", p, positions, buttons)
	}
	p.move(11, 0, 1, position)
	p.button(12, 0, .5, position, apply)
	p.move(11, 0, 1, position)
	if positions != 3 || buttons != 2 || p.latest != 12 || p.y != .5 {
		t.Fatal("drop target changed")
	}
}

func TestPointerWarmStandbyKeepsSequenceDomains(t *testing.T) {
	var relay, direct pointerOrder
	positions := 0
	at := func(float64, float64) { positions++ }
	relay.move(400, 1, 1, at)
	direct.move(1, 0, 0, at)
	direct.button(2, .5, .5, at, func() {})
	relay.move(399, 0, 0, at)
	relay.button(401, .3, .4, at, func() {})
	if positions != 4 || relay.latest != 401 || direct.latest != 2 {
		t.Fatal("transport sequence domains interfered")
	}
}

func BenchmarkPointerOrder(b *testing.B) {
	var p pointerOrder
	var x float64
	emit := func(v, _ float64) { x = v }
	var seq uint32
	b.ReportAllocs()
	for b.Loop() {
		seq++
		p.move(seq, .5, .5, emit)
	}
	if x != .5 {
		b.Fatal("no movement")
	}
}

func TestDiscreteWheelRemainder(t *testing.T) {
	var x, y int
	if discreteWheel(&x, 20) != 0 || discreteWheel(&y, -40) != 0 || discreteWheel(&x, 100) != 120 || discreteWheel(&y, -210) != -240 || x != 0 || y != -10 {
		t.Fatalf("wheel residues %d %d", x, y)
	}
	if discreteWheel(&x, 32767) != 1440 {
		t.Fatal("unbounded wheel burst")
	}
}
