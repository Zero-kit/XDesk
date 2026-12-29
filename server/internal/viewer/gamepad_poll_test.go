package viewer

import (
	"testing"
	"time"

	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/gamepad"
)

func TestGamepadPollerOnlyFastPollsAttachedSlots(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.connected.Store(true)
	var attached bool
	var polls [4]int
	p := gamepad.Poller[*attempt]{Read: func(i int) (stream.GamepadState, bool) {
		polls[i]++
		return stream.GamepadState{Index: i, Buttons: 1}, attached && i == 2
	}}
	now := time.Now()
	if s.sampleGamepads(&p, now) != gamepad.ScanInterval || polls != [4]int{1, 1, 1, 1} {
		t.Fatalf("idle scan: %v", polls)
	}
	attached = true
	now = now.Add(gamepad.ScanInterval)
	if s.sampleGamepads(&p, now) != gamepad.PollInterval || s.inputGamepads != 4 {
		t.Fatal("controller not discovered")
	}
	for range 20 {
		now = now.Add(gamepad.PollInterval)
		s.sampleGamepads(&p, now)
	}
	if polls != [4]int{2, 2, 22, 2} || s.gamepadSeq != 1 {
		t.Fatalf("unnecessary polling or duplicate input: %v seq=%d", polls, s.gamepadSeq)
	}
	s.gamepadBlurred.Store(true)
	s.ResetInput()
	s.sampleGamepads(&p, now)
	s.gamepadBlurred.Store(false)
	s.sampleGamepads(&p, now)
	if s.inputGamepads != 4 || polls[2] != 23 {
		t.Fatal("held input not resynced on focus gain")
	}
	attached = false
	if s.sampleGamepads(&p, now) != gamepad.ScanInterval || s.inputGamepads != 0 {
		t.Fatal("unplug did not release controller and stop fast polling")
	}
}
