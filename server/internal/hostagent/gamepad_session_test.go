package hostagent

import (
	"testing"

	"xdesk/server/internal/hostagent/gamepad"
	"xdesk/server/internal/stream"
)

func TestGamepadSessionOrdersAndRetriesAfterReset(t *testing.T) {
	a := NewAgent(Config{})
	attempts := 0
	a.gamepads.Open = func(*gamepad.Client, int) (gamepad.Device, string) { attempts++; return nil, "gamepad_unsupported" }
	slot := a.reservePeer(t.Context(), signalingEnvelope{From: "controller", Type: "rtc.offer", SessionID: "desktop"})
	ps := &peerSession{rootCtx: slot.ctx, cancel: slot.cancel, relayCtrlCh: make(chan []byte, 8)}
	if !a.attachPeer(slot, ps) {
		t.Fatal("attach")
	}
	defer a.retirePeer(slot)
	// Simulate desktop authorization even on a Wayland builder.
	ps.portal.Store(nil)
	press := func(seq uint32) {
		raw := stream.GamepadState{Buttons: 1}.Encode(seq)
		ps.handleInputPacket(raw[:])
	}
	press(1)
	press(2)
	ps.resetGamepadsThrough(3)
	press(2)
	if attempts != 1 || len(ps.relayCtrlCh) != 1 {
		t.Fatalf("attempts=%d notices=%d", attempts, len(ps.relayCtrlCh))
	}
	press(4)
	if attempts != 2 || len(ps.relayCtrlCh) != 1 {
		t.Fatal("only a fresh report should retry; notices remain deduplicated")
	}
}
