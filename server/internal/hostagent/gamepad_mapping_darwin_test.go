//go:build darwin && cgo

package hostagent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"xdesk/server/internal/stream"
)

func TestMacMappingExplicitAndIsolated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		body    string
		enabled bool
	}{{"{}", false}, {"{", false}, {"{\"mac_gamepad_mapping\":true}", true}} {
		if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		if macGamepadMapping(path) != tc.enabled {
			t.Fatal("unexpected mapping choice", tc)
		}
	}
	ps := &peerSession{rootCtx: t.Context()}
	var events []heldControl
	h := &heldInputs{send: func(c heldControl, _ bool) { events = append(events, c) }}
	moved := make(chan [2]int, 1)
	pad := newMappedPad(ps.rootCtx, h, func(dx, dy int) {
		select {
		case moved <- [2]int{dx, dy}:
		default:
		}
	})
	defer pad.Close()
	h.set(ps, heldControl{vk: 'W'}, true)
	pad.Write(stream.GamepadState{LY: 30000, RX: 32767, RT: 255, Buttons: 0x1000})
	select {
	case delta := <-moved:
		if delta[0] <= 0 || delta[1] != 0 {
			t.Fatal(delta)
		}
	case <-time.After(time.Second):
		t.Fatal("no held-stick movement")
	}
	pad.Write(stream.GamepadState{LY: 11000})
	if pad.stop != nil || pad.down != 1<<16 || len(events) != 5 {
		t.Fatal("trigger or A release, movement hysteresis", pad.down, events)
	}
	pad.Close()
	if len(events) != 5 {
		t.Fatal("released a keyboard-owned key")
	}
	h.release(ps)
	if len(events) != 6 || events[5].vk != 'W' {
		t.Fatal(events)
	}
}
