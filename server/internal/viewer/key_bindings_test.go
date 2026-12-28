package viewer

import (
	"slices"
	"testing"
)

func TestKeyBindingFollowsPressAcrossSwap(t *testing.T) {
	keys := make(keyBindings)
	var sent []keyboardPacket
	send := func(v any) bool { sent = append(sent, v.(keyboardPacket)); return true }
	keys.dispatch(0x11, true, false, send)
	keys.dispatch(0x11, true, true, send) // auto-repeat
	keys.dispatch(0x11, false, true, send)
	keys.dispatch(0x5b, true, true, send)
	keys.dispatch(0x5c, true, true, send)
	keys.dispatch(0x5b, false, false, send)
	keys.dispatch(0x5b, false, false, send) // stale up must not release right Command
	if keys[0x5c] != 0x11 || len(sent) != 4 {
		t.Fatalf("alias released early: keys=%v sent=%v", keys, sent)
	}
	keys.dispatch(0x5c, false, false, send)
	keys.dispatch(0x11, true, true, send)
	keys.dispatch(0x11, false, false, send)
	want := []keyboardPacket{
		{"key", 0x11, true}, {"key", 0x11, true}, {"key", 0x11, false},
		{"key", 0x11, true}, {"key", 0x11, false},
		{"key", 0x5b, true}, {"key", 0x5b, false},
	}
	if len(keys) != 0 || !slices.Equal(sent, want) {
		t.Fatalf("keys=%v, sent=%v, want=%v", keys, sent, want)
	}
}

func TestKeyBindingTracksOnlySuccessfulSends(t *testing.T) {
	keys := make(keyBindings)
	fail := func(any) bool { return false }
	keys.dispatch(65, true, false, fail)
	if len(keys) > 0 {
		t.Fatal("tracked failed key-down")
	}
	keys.dispatch(65, true, false, func(any) bool { return true })
	keys.dispatch(65, false, false, fail)
	if keys[65] != 65 {
		t.Fatal("lost pending key-up")
	}
}
