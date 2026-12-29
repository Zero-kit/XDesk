package hostagent

import (
	"context"
	"encoding/json"
	"image"
	"sync/atomic"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/capture"
	hostinput "xdesk/server/internal/hostagent/input"
)

func TestCursorOverlayPreferences(t *testing.T) {
	ps := &peerSession{applied: capture.State{Pipeline: "Wayland"}}
	flag := true
	if _, overlay := ps.cursorPreferences(&flag, &flag); overlay {
		t.Fatal("overlay accepted outside Wayland")
	}
	portal := &portalInput{cursor: func() hostinput.Observation { return hostinput.Observation{} }}
	ps.portal.Store(portal)
	remote, layer := ps.cursorPreferences(&flag, &flag)
	if !remote || !layer || ps.updateCursorMode(remote, layer) || !ps.applied.CursorOverlay || ps.applied.CursorUnavailable {
		t.Fatal("metadata cursor requires no capture restart")
	}
	if remote, layer := ps.cursorPreferences(nil, nil); !remote || !layer {
		t.Fatal("quality update canceled cursor")
	}
	if remote, layer := ps.cursorPreferences(&flag, nil); !remote || layer || !ps.updateCursorMode(remote, layer) {
		t.Fatal("no opt-in must switch back to embedded cursor")
	}
	if ps.updateCursorMode(false, false) || ps.applied.CursorOverlay || ps.remoteCursor {
		t.Fatal("could not switch to local cursor")
	}
	portal.cursorFailed.Store(true)
	if !ps.updateCursorMode(true, true) {
		t.Fatal("reused failed observer")
	}
	ps.remoteCursor, ps.cursorOverlay = true, true
	ps.confirmCursor(&ps.applied, true)
	if !ps.applied.CursorUnavailable || ps.applied.CursorOverlay {
		t.Fatal("claimed failed cursor observer")
	}
	ps.applied.CursorIncluded = true
	ps.confirmCursor(&ps.applied, true)
	if ps.applied.CursorUnavailable || ps.applied.CursorOverlay {
		t.Fatal("duplicated an embedded cursor")
	}
}

func TestCursorOverlayPositionBounded(t *testing.T) {
	portal := &portalInput{}
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 1), applied: capture.State{CursorOverlay: true}}
	ps.portal.Store(portal)
	pos := overlayPositionSync{source: portal}
	sample := hostinput.Observation{CursorSample: hostinput.CursorSample{CursorShowing: true, X: 50, Y: 99}, Bounds: image.Rect(0, 0, 101, 100)}
	then := time.Now()
	send := func(ms int, lock bool) {
		pos.send(t.Context(), ps, sample, lock, then.Add(time.Duration(ms)*time.Millisecond))
	}
	expect := func(visible bool, x, y float64) {
		t.Helper()
		if len(ps.relayCtrlCh) != 1 {
			t.Fatal("missing position")
		}
		var pkt struct {
			Type    string
			Visible bool
			X, Y    float64
		}
		b := <-ps.relayCtrlCh
		if json.Unmarshal(b[1:], &pkt) != nil || pkt.Type != "cursor.position" || pkt.Visible != visible || pkt.X != x || pkt.Y != y {
			t.Fatalf("unexpected position %q", b)
		}
	}
	send(0, false)
	expect(true, .5, 1)
	sample.X = 60
	send(8, false)
	if len(ps.relayCtrlCh) != 0 {
		t.Fatal("unbounded motion")
	}
	sample.X = 77
	send(16, false)
	send(17, true) // queue full: retry latest visibility next tick
	expect(true, .77, 1)
	send(18, true)
	expect(false, 0, 0)
	send(19, false)
	expect(true, .77, 1)
	send(50, false)
	send(1000, false)
	ps.applied.CursorOverlay = false
	sample.X = 99
	send(2000, false)
	if len(ps.relayCtrlCh) != 0 {
		t.Fatal("idle or disabled overlay sent positions")
	}
}

func TestCursorOverlayObserverFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var failed atomic.Bool
	ps := &peerSession{rootCtx: ctx, relayCtrlCh: make(chan []byte, 16), applied: capture.State{Pipeline: "Wayland"}}
	ps.portal.Store(&portalInput{cursor: func() hostinput.Observation {
		return hostinput.Observation{CursorSample: hostinput.CursorSample{CursorShowing: true, X: 1, Y: 1}, Bounds: image.Rect(0, 0, 5, 5), Lost: failed.Load()}
	}})
	a := new(Agent)
	done := make(chan struct{})
	go func() { defer close(done); a.runSmartMouseLoop(ctx, ps) }()
	defer func() { cancel(); <-done }()
	type message struct {
		Type        string `json:"type"`
		Overlay     *bool  `json:"cursor_overlay"`
		Unavailable bool   `json:"remote_cursor_unavailable"`
	}
	next := func(want string) message {
		t.Helper()
		var pkt message
		select {
		case b := <-ps.relayCtrlCh:
			if json.Unmarshal(b[1:], &pkt) != nil || pkt.Type != want {
				t.Fatalf("want %s got %q", want, b)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("missing %s", want)
		}
		return pkt
	}
	next("cursor.state")
	time.Sleep(3 * hostinput.SampleInterval)
	ps.capLock.Lock()
	ps.updateCursorMode(true, true)
	ps.cursorAckPending.Store(true)
	ps.capLock.Unlock()
	if p := next("stream.state"); p.Overlay == nil || !*p.Overlay || p.Unavailable {
		t.Fatal("missing activation acknowledgement")
	}
	next("cursor.position")
	failed.Store(true)
	if p := next("stream.state"); p.Overlay == nil || *p.Overlay || !p.Unavailable {
		t.Fatal("missing fallback acknowledgement")
	}
	time.Sleep(3 * hostinput.SampleInterval)
	if len(ps.relayCtrlCh) != 0 {
		t.Fatal("duplicate notification or position after failure")
	}
}

func TestCursorOverlayDefersConfirmationUntilPositionSendFinishes(t *testing.T) {
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 4), applied: capture.State{Pipeline: "Wayland", CursorOverlay: true}}
	ps.portal.Store(&portalInput{cursor: func() hostinput.Observation { return hostinput.Observation{} }})
	a := new(Agent)
	ps.cursorPositionSend.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ps.capLock.Lock()
		ps.applied.CursorOverlay = false
		ps.capLock.Unlock()
		a.publishCaptureState(ps, nil)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		ps.cursorPositionSend.Unlock()
		<-done
		t.Fatal("capture state blocked on position IO")
	}
	ps.cursorPositionSend.Unlock()
	if !ps.cursorAckPending.Load() || len(ps.relayCtrlCh) != 0 {
		t.Fatal("overlay cancellation overtook an in-flight position")
	}
	a.publishCaptureState(ps, nil)
	if ps.cursorAckPending.Load() || len(ps.relayCtrlCh) != 1 {
		t.Fatal("latest capture state wasn't retried after sending the position")
	}
	var ack capture.State
	if raw := <-ps.relayCtrlCh; json.Unmarshal(raw[1:], &ack) != nil || ack.Type != "stream.state" || ack.CursorOverlay {
		t.Fatalf("unexpected cancellation confirmation: %s", raw)
	}
}

func TestCursorOverlayDoesNotHoldCaptureLockDuringPositionSend(t *testing.T) {
	portal := &portalInput{}
	ps := &peerSession{rootCtx: t.Context(), applied: capture.State{CursorOverlay: true}}
	ps.portal.Store(portal)
	position := overlayPositionSync{source: portal}
	sample := hostinput.Observation{
		Bounds:       image.Rect(0, 0, 10, 10),
		CursorSample: hostinput.CursorSample{CursorShowing: true, X: 4, Y: 4},
	}
	// Stall a first position at the WebRTC control-channel lookup.
	ps.ctrlLock.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		position.send(t.Context(), ps, sample, false, time.Now())
	}()
	defer func() { ps.ctrlLock.Unlock(); <-done }()
	deadline := time.Now().Add(time.Second)
	for ps.cursorPositionSend.TryLock() {
		ps.cursorPositionSend.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("position send didn't reach the control path")
		}
		time.Sleep(time.Millisecond)
	}
	// The send guard is claimed before capLock is unlocked. Allow that
	// handoff to finish and keep the control lookup stalled throughout.
	for !ps.capLock.TryLock() {
		if time.Now().After(deadline) {
			t.Fatal("a stalled position send retained capLock")
		}
		time.Sleep(time.Millisecond)
	}
	ps.capLock.Unlock()
}

func TestCursorOverlayControlHotSwitch(t *testing.T) {
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 2), applied: capture.State{Pipeline: "Wayland"}}
	ps.portal.Store(&portalInput{cursor: func() hostinput.Observation { return hostinput.Observation{} }})
	a := new(Agent)
	for _, enabled := range []bool{true, false, true} {
		raw, _ := json.Marshal(map[string]any{"type": "stream.prefs", "remote_cursor": enabled, "cursor_overlay": enabled})
		a.handleControlPacket(ps, raw)
		if len(ps.relayCtrlCh) != 1 {
			t.Fatal("cursor-only toggle restarted capture or skipped confirmation")
		}
		var ack struct {
			Overlay  *bool `json:"cursor_overlay"`
			Pipeline string
		}
		if err := json.Unmarshal((<-ps.relayCtrlCh)[1:], &ack); err != nil || ack.Overlay == nil || *ack.Overlay != enabled || ack.Pipeline != "Wayland" {
			t.Fatalf("toggle confirmation %+v %v", ack, err)
		}
	}
	if ps.cursorOverlayRev != 3 {
		t.Fatal("missing resync on a rapid disable/re-enable")
	}
}
