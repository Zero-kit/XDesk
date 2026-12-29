package gamepad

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

func (p *fakeHostPad) Write(s stream.GamepadState) string {
	p.reports = append(p.reports, s)
	return p.failure
}
func (p *fakeHostPad) Close() { p.closed = true }

func testClient(t *testing.T, r *Router) (*Client, chan []byte) {
	messages := make(chan []byte, 32)
	return r.Bind(t.Context(), func() bool { return true }, func(raw []byte) bool { messages <- append([]byte{3}, raw...); return true }), messages
}

func TestGamepadRouteIsolationAndExpiry(t *testing.T) {
	var pads []*fakeHostPad
	router := Router{Open: func(_ *Client, i int) (Device, string) {
		p := &fakeHostPad{}
		pads = append(pads, p)
		return p, ""
	}}
	defer router.CloseAll()
	p1, first := testClient(t, &router)
	p2, second := testClient(t, &router)
	p1.Route(stream.GamepadState{})
	if len(pads) > 0 {
		t.Fatal("idle report created a virtual controller")
	}
	p1.Route(stream.GamepadState{Buttons: 1})
	p2.Route(stream.GamepadState{Buttons: 2})
	p2.Route(stream.GamepadState{})
	if len(pads) != 2 || len(pads[0].reports) != 1 || len(pads[1].reports) != 2 {
		t.Fatal("peers shared a device")
	}
	recv := func(replies chan []byte, want int) {
		t.Helper()
		select {
		case pkt := <-replies:
			var msg map[string]any
			if len(pkt) == 0 || pkt[0] != 3 || json.Unmarshal(pkt[1:], &msg) != nil || msg["type"] != "gp.rumble" || msg["i"] != float64(0) || msg["large"] != float64(want) {
				t.Fatalf("incorrect feedback %q", pkt)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("feedback timed out")
		}
	}
	router.Rumble(1, 155, 90)
	recv(second, 155)
	recv(second, 155) // Continuous feedback outlives the first impulse.
	router.Rumble(1, 0, 0)
	recv(second, 0)
	if len(first) != 0 {
		t.Fatal("rumble broadcast to another peer")
	}
	old := router.slots[1].Load()
	p2.Release(0)
	if !pads[1].closed || pads[0].closed {
		t.Fatal("incorrect release")
	}
	p3, third := testClient(t, &router)
	p3.Route(stream.GamepadState{Buttons: 4})
	router.rumbleBound(1, old, 250, 250)
	router.Rumble(1, 125, 1)
	recv(third, 125)
	if len(second) != 0 {
		t.Fatal("released peer still receiving")
	}
	p3.Release(0)
	p1.Release(0)
}
func TestGamepadOpenFailureNoProbeLoop(t *testing.T) {
	attempts := 0
	router := Router{Open: func(_ *Client, _ int) (Device, string) { attempts++; return nil, "gamepad_mac_hid" }}
	ps, replies := testClient(t, &router)
	for i := 1; i <= 128; i++ {
		ps.Route(stream.GamepadState{Buttons: uint16(i)})
	}
	if attempts != 1 || len(replies) != 1 || router.slots[0].Load() != nil {
		t.Fatalf("attempts=%d notices=%d", attempts, len(replies))
	}
	ps.Release(0)
}

func TestGamepadFirstWriteFailureReleasesSlot(t *testing.T) {

	failed := &fakeHostPad{failure: "gamepad_mac_hid"}
	attempts := 0
	r := Router{Open: func(ps *Client, slot int) (Device, string) {
		attempts++
		if attempts == 1 {
			return failed, ""
		}
		return &fakeHostPad{}, ""
	}}
	defer r.CloseAll()
	owner, _ := testClient(t, &r)
	other, _ := testClient(t, &r)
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
	owner.Release(0)
	if got := r.write(owner, state); got != "" || r.slots[1].Load() == nil || r.slots[1].Load().peer != owner {
		t.Fatalf("controller could not retry after reset, result=%q", got)
	}
}

func TestGamepadNoticeAndRetryScopedToController(t *testing.T) {
	var owner *Client
	var opened int
	r := &Router{Open: func(ps *Client, slot int) (Device, string) {
		if ps == owner && opened == 0 {
			opened++
			return nil, "gamepad_linux"
		}
		return &fakeHostPad{}, ""
	}}
	defer r.CloseAll()
	owner, first := testClient(t, r)
	other, second := testClient(t, r)
	press := func(ps *Client) {
		ps.Route(stream.GamepadState{Buttons: 1})
	}
	press(owner)
	press(owner)
	press(other)
	if len(first) != 1 || len(second) != 0 || r.slots[0].Load() == nil || r.slots[0].Load().peer != other {
		t.Fatal("driver failure consumed another player's slot or notified the wrong peer")
	}
	owner.Release(0)
	press(owner)
	if r.slots[1].Load() == nil || r.slots[1].Load().peer != owner {
		t.Fatal("reset did not re-enable virtual controller creation")
	}
}
