package hostagent

import (
	"context"
	"slices"
	"sync"
	"testing"
)

func TestDisconnectReleasesOnlyOwnedInput(t *testing.T) {
	// Exercise shared desktop injection regardless of the test runner's session.
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	a := NewAgent(Config{DeviceID: "test"})
	// Replace all key and mouse button injection before processing any input.
	downs, ups := map[heldControl]int{}, map[heldControl]int{}
	a.inputs.send = func(c heldControl, down bool) {
		if down {
			downs[c]++
		} else {
			ups[c]++
		}
	}
	attach := func(id string) *peerSlot {
		slot := a.reservePeer(t.Context(), signalingEnvelope{From: id, SessionID: id})
		ctx, cancel := context.WithCancel(slot.ctx)
		t.Cleanup(cancel)
		if !a.attachPeer(slot, &peerSession{rootCtx: ctx, cancel: cancel}) {
			t.Fatal("failed to attach synthetic peer")
		}
		return slot
	}
	first, second := attach("first"), attach("second")
	key, shared, left, right := heldControl{vk: 87}, heldControl{vk: 17}, heldControl{button: 0}, heldControl{button: 2}
	for _, peer := range []*peerSession{first.peer, second.peer} {
		a.handleControlPacket(peer, []byte(`{"type":"key","vk":17,"down":true}`))
		a.handleControlPacket(peer, []byte(`{"type":"mb","btn":0,"dn":true}`))
	}
	for range 2 {
		a.handleControlPacket(first.peer, []byte(`{"type":"key","vk":87,"down":true}`))
	}
	a.handleControlPacket(first.peer, []byte(`{"type":"mb","btn":2,"dn":true}`))
	a.handleControlPacket(second.peer, []byte(`{"type":"key","vk":87,"down":false}`))
	a.handleControlPacket(second.peer, []byte(`{"type":"mb","btn":2,"dn":false}`))
	if len(ups) != 0 || downs[key] != 2 || downs[shared] != 1 || downs[left] != 1 || downs[right] != 1 {
		t.Fatalf("repeat, shared press or unrelated release mishandled: down=%v up=%v", downs, ups)
	}
	a.retirePeer(first)
	a.handleControlPacket(first.peer, []byte(`{"type":"key","vk":87,"down":true}`))
	if len(ups) != 2 || ups[key] != 1 || ups[right] != 1 || downs[key] != 2 {
		t.Fatalf("disconnect released another peer's controls or missed a release: down=%v up=%v", downs, ups)
	}
	for range 2 {
		a.handleControlPacket(second.peer, []byte(`{"type":"input.reset"}`))
	}
	if len(ups) != 4 || ups[shared] != 1 || ups[left] != 1 || len(a.inputs.owners) != 0 {
		t.Fatalf("reset lost or repeated a release: %v", ups)
	}
}

func TestHeldInputCancelDuringPress(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ps := &peerSession{rootCtx: ctx, cancel: cancel}
	a := NewAgent(Config{DeviceID: "test"})
	pressed, resume := make(chan struct{}), make(chan struct{})
	var events []bool
	a.inputs.send = func(_ heldControl, down bool) {
		events = append(events, down)
		if down {
			close(pressed)
			<-resume
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		a.inputs.set(ps, heldControl{vk: 65}, true)
	}()
	<-pressed
	go func() {
		defer wg.Done()
		a.shutdownPeer(ps)
	}()
	<-ctx.Done()
	close(resume)
	wg.Wait()
	a.inputs.set(ps, heldControl{vk: 65}, true)
	if len(events) != 2 || !events[0] || events[1] || len(a.inputs.owners) != 0 {
		t.Fatalf("expected a single ordered press and release, got %v", events)
	}
}

func TestHeldInputWarmFallbackTransfersRelease(t *testing.T) {
	a := NewAgent(Config{DeviceID: "test-host"})
	var presses, releases int
	a.inputs.send = func(_ heldControl, down bool) {
		if down {
			presses++
		} else {
			releases++
		}
	}
	direct := &peerSession{rootCtx: t.Context()}
	relay := &peerSession{rootCtx: t.Context(), handoverTo: direct}
	for _, c := range []heldControl{{vk: 87}, {button: 0}} {
		a.inputs.set(direct, c, true)
	}
	a.moveHandoverDisplays(relay, false)
	a.inputs.release(direct)
	a.inputs.set(direct, heldControl{button: 0}, false)
	if !direct.standby.Load() || presses != 2 || releases != 0 {
		t.Fatalf("premature replay or release: %d/%d", presses, releases)
	}
	a.inputs.set(relay, heldControl{button: 0}, false)
	a.inputs.set(relay, heldControl{vk: 87}, false)
	if releases != 2 || len(a.inputs.owners) != 0 {
		t.Fatal("relay failed to release held controls")
	}
}

func TestHeldInputNoTransferToClosedRoute(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h := heldInputs{}
	var balance int
	h.send = func(_ heldControl, down bool) {
		if down {
			balance++
		} else {
			balance--
		}
	}
	from := &peerSession{rootCtx: t.Context()}
	to := &peerSession{rootCtx: ctx}
	h.set(from, heldControl{vk: 87}, true)
	h.transfer(from, to)
	if balance != 0 || len(h.owners) > 0 {
		t.Fatal("closed relay inherited input")
	}
}

func TestShortcutPreservesHeldModifiersAndPortalPermission(t *testing.T) {
	type event struct {
		vk   uint16
		down bool
	}
	a := NewAgent(Config{})
	var events []event
	a.inputs.send = func(c heldControl, down bool) {
		events = append(events, event{c.vk, down})
	}
	remote := &peerSession{rootCtx: t.Context()}
	other := &peerSession{rootCtx: t.Context()}
	remote.portal.Store(blockedPortalInput)
	const shortcut = `{"type":"shortcut","combo":"Ctrl+Shift+Esc"}`
	a.handleControlPacket(remote, []byte(shortcut))
	if len(events) != 0 {
		t.Fatalf("ungranted portal emitted shortcut events: %v", events)
	}
	portal := &portalInput{desktopGranted: true}
	remote.portal.Store(portal)
	other.portal.Store(portal)
	a.inputs.set(remote, heldControl{vk: 0xA3}, true) // right Ctrl
	a.inputs.set(other, heldControl{vk: 0x10}, true)  // generic Shift
	a.handleControlPacket(remote, []byte(shortcut))
	a.inputs.release(remote)
	a.inputs.release(other)
	want := []event{{0xA3, true}, {0x10, true}, {0x1B, true}, {0x1B, false}, {0xA3, false}, {0x10, false}}
	if !slices.Equal(events, want) {
		t.Fatalf("shortcut changed an already-held key: got %v want %v", events, want)
	}

	events = nil
	a.handleControlPacket(remote, []byte(shortcut))
	want = []event{{0x11, true}, {0x10, true}, {0x1B, true}, {0x1B, false}, {0x10, false}, {0x11, false}}
	if !slices.Equal(events, want) {
		t.Fatalf("shortcut emitted incorrectly ordered events: got %v want %v", events, want)
	}
}
