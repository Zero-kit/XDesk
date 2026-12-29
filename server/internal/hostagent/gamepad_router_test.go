package hostagent

import (
	"encoding/json"
	"testing"
	"time"

	"xdesk/server/internal/stream"
)

type fakeHostPad struct {
	reports []stream.GamepadState
	closed  bool
	failure string
}

func (p *fakeHostPad) write(s stream.GamepadState) string {
	p.reports = append(p.reports, s)
	return p.failure
}
func (p *fakeHostPad) close() { p.closed = true }

func TestGamepadRouteIsolationAndExpiry(t *testing.T) {
	var pads []*fakeHostPad
	router := padRouter{open: func(_ *peerSession, i int) (hostPad, string) {
		p := &fakeHostPad{}
		pads = append(pads, p)
		return p, ""
	}}
	defer router.closeAll()
	peer := func() *peerSession {
		return &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 12), pads: &router}
	}
	p1, p2 := peer(), peer()
	send := func(ps *peerSession, g stream.GamepadState, seq uint32) {
		b := g.Encode(seq)
		ps.handleInputPacket(b[:])
	}
	send(p1, stream.GamepadState{}, 1)
	if len(pads) > 0 {
		t.Fatal("idle report created a virtual controller")
	}
	send(p1, stream.GamepadState{Buttons: 1}, 2)
	send(p2, stream.GamepadState{Buttons: 2}, 1)
	send(p2, stream.GamepadState{}, 2)
	if len(pads) != 2 || len(pads[0].reports) != 1 || len(pads[1].reports) != 2 {
		t.Fatal("peers shared a device")
	}
	recv := func(ps *peerSession, want int) {
		t.Helper()
		select {
		case pkt := <-ps.relayCtrlCh:
			var msg map[string]any
			if len(pkt) == 0 || pkt[0] != 3 || json.Unmarshal(pkt[1:], &msg) != nil || msg["type"] != "gp.rumble" || msg["i"] != float64(0) || msg["large"] != float64(want) {
				t.Fatalf("incorrect feedback %q", pkt)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("feedback timed out")
		}
	}
	router.rumble(1, 155, 90)
	recv(p2, 155)
	recv(p2, 155) // Continuous feedback outlives the first impulse.
	router.rumble(1, 0, 0)
	recv(p2, 0)
	if len(p1.relayCtrlCh) != 0 {
		t.Fatal("rumble broadcast to another peer")
	}
	old := router.slots[1].Load()
	p2.resetGamepads()
	if !pads[1].closed || pads[0].closed {
		t.Fatal("incorrect release")
	}
	p3 := peer()
	send(p3, stream.GamepadState{Buttons: 4}, 1)
	router.rumbleBound(1, old, 250, 250)
	router.rumble(1, 125, 1)
	recv(p3, 125)
	if len(p2.relayCtrlCh) != 0 {
		t.Fatal("released peer still receiving")
	}
	p3.resetGamepads()
	p1.resetGamepads()
}
func TestGamepadOpenFailureNoProbeLoop(t *testing.T) {
	attempts := 0
	router := padRouter{open: func(_ *peerSession, _ int) (hostPad, string) { attempts++; return nil, "gamepad_mac_hid" }}
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 2), pads: &router}
	for i := 1; i <= 128; i++ {
		b := stream.GamepadState{Buttons: uint16(i)}.Encode(uint32(i))
		ps.handleInputPacket(b[:])
	}
	if attempts != 1 || len(ps.relayCtrlCh) != 1 || router.slots[0].Load() != nil {
		t.Fatalf("attempts=%d notices=%d", attempts, len(ps.relayCtrlCh))
	}
	ps.resetGamepads()
}

func TestGamepadFirstWriteFailureReleasesSlot(t *testing.T) {
	owner := &peerSession{rootCtx: t.Context()}
	other := &peerSession{rootCtx: t.Context()}
	failed := &fakeHostPad{failure: "gamepad_mac_hid"}
	attempts := 0
	r := padRouter{open: func(ps *peerSession, slot int) (hostPad, string) {
		attempts++
		if attempts == 1 {
			return failed, ""
		}
		return &fakeHostPad{}, ""
	}}
	defer r.closeAll()
	owner.pads, other.pads = &r, &r
	state := stream.GamepadState{Buttons: 1}
	if got := r.write(owner, state); got != failed.failure || !failed.closed || r.slots[0].Load() != nil {
		t.Fatalf("failed write left a device or slot occupied, result=%q", got)
	}
	if got := r.write(owner, state); got != failed.failure || attempts != 1 {
		t.Fatalf("failed controller retried without reset, result=%q attempts=%d", got, attempts)
	}
	if got := r.write(other, state); got != "" || r.slots[0].Load() == nil || r.slots[0].Load().peer != other {
		t.Fatalf("released slot was not reused, result=%q", got)
	}
	owner.resetGamepads()
	if got := r.write(owner, state); got != "" || r.slots[1].Load() == nil || r.slots[1].Load().peer != owner {
		t.Fatalf("controller could not retry after reset, result=%q", got)
	}
}

func TestGamepadNoticeAndRetryScopedToController(t *testing.T) {
	owner := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 4)}
	other := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 4)}
	var opened int
	r := &padRouter{open: func(ps *peerSession, slot int) (hostPad, string) {
		if ps == owner && opened == 0 {
			opened++
			return nil, "gamepad_linux"
		}
		return &fakeHostPad{}, ""
	}}
	defer r.closeAll()
	owner.pads, other.pads = r, r
	press := func(ps *peerSession, seq uint32) {
		b := stream.GamepadState{Buttons: 1}.Encode(seq)
		ps.handleInputPacket(b[:])
	}
	press(owner, 1)
	press(owner, 2)
	press(other, 1)
	if len(owner.relayCtrlCh) != 1 || len(other.relayCtrlCh) != 0 || r.slots[0].Load() == nil || r.slots[0].Load().peer != other {
		t.Fatal("driver failure consumed another player's slot or notified the wrong peer")
	}
	owner.resetGamepadsThrough(3)
	press(owner, 4)
	if r.slots[1].Load() == nil || r.slots[1].Load().peer != owner {
		t.Fatal("reset did not re-enable virtual controller creation")
	}
}
