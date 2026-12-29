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
				peer.pointer.Move(m.PointerSeq, m.X, m.Y, position)
			}
			button := func(seq uint32, x, y float64, down bool) {
				peer.pointer.Button(seq, x, y, position, func() { held.set(peer, heldControl{button: 0}, down) })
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
			if !slices.Equal(events, want) || len(held.owners) > 0 || peer.pointer.Latest() != hover {
				t.Fatalf("lost target or repeated action: got %v want %v", events, want)
			}
		})
	}
}
