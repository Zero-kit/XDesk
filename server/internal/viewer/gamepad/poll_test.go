package gamepad

import (
	"testing"
	"time"
	"xdesk/server/internal/stream"
)

func TestRouteChangesResyncAndUnplugReleasesHeldButtons(t *testing.T) {
	live := true
	p := Poller[int]{Read: func(idx int) (stream.GamepadState, bool) {
		return stream.GamepadState{Index: idx, Buttons: 2}, idx == 3 && live
	}}
	now := time.Unix(0, 0)
	reports := 0
	emit := func(state stream.GamepadState, attached bool) {
		reports++
		if attached != live || state.Index != 3 || (state.Buttons == 2) != live {
			t.Fatal(state, attached)
		}
	}
	for i, route := range []int{1, 1, 2, 0, 2} {
		if p.Sample(route, now, emit) != PollInterval {
			t.Fatal("incorrect active polling interval")
		}
		now = now.Add(PollInterval)
		if want := []int{1, 1, 2, 2, 3}[i]; reports != want {
			t.Fatalf("step %d: %d reports, want %d", i, reports, want)
		}
	}
	live = false
	if p.Sample(2, now, emit) != ScanInterval || reports != 4 {
		t.Fatal("unplug did not release controller")
	}
}
