package viewer

import (
	"testing"
	"time"

	"xdesk/server/internal/stream"
)

func TestGamepadPollerOnlyFastPollsAttachedSlots(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.connected.Store(true)
	var attached bool
	var polls [4]int
	p := gamepadPoller{read: func(i int) (stream.GamepadState, bool) {
		polls[i]++
		return stream.GamepadState{Index: i, Buttons: 1}, attached && i == 2
	}}
	now := time.Now()
	if p.sample(s, now) != gamepadScanInterval || polls != [4]int{1, 1, 1, 1} {
		t.Fatalf("idle scan: %v", polls)
	}
	attached = true
	now = now.Add(gamepadScanInterval)
	if p.sample(s, now) != gamepadPollInterval || s.inputGamepads != 4 {
		t.Fatal("controller not discovered")
	}
	for range 20 {
		now = now.Add(gamepadPollInterval)
		p.sample(s, now)
	}
	if polls != [4]int{2, 2, 22, 2} || s.gamepadSeq != 1 {
		t.Fatalf("unnecessary polling or duplicate input: %v seq=%d", polls, s.gamepadSeq)
	}
	s.gamepadBlurred.Store(true)
	s.ResetInput()
	p.sample(s, now)
	s.gamepadBlurred.Store(false)
	p.sample(s, now)
	if s.inputGamepads != 4 || polls[2] != 23 {
		t.Fatal("held input not resynced on focus gain")
	}
	attached = false
	if p.sample(s, now) != gamepadScanInterval || s.inputGamepads != 0 {
		t.Fatal("unplug did not release controller and stop fast polling")
	}
}
