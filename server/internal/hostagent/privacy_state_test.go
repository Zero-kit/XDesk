package hostagent

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestPrivacyStateReportsAppliedOutputs(t *testing.T) {
	a := NewAgent(Config{})
	if s := a.privacyStateLocked(); s.Enabled || !s.Complete {
		t.Fatalf("idle state %+v", s)
	}
	a.privacyActive.Store(true)
	if s := a.privacyStateLocked(); s.Enabled || s.Complete {
		t.Fatalf("failed blackout reported success %+v", s)
	}
	a.mute.active = true
	if s := a.privacyStateLocked(); !s.Enabled || s.Complete {
		t.Fatalf("mute alone reported a complete blackout %+v", s)
	}
	a.privacyActive.Store(false)
	if s := a.privacyStateLocked(); !s.Enabled || s.Complete {
		t.Fatalf("pending audio restore reported success %+v", s)
	}
}

func TestPrivacyAcknowledgementAndObservers(t *testing.T) {
	a := NewAgent(Config{})
	join := func(id string, headless bool) *peerSession {
		slot := a.reservePeer(context.Background(), signalingEnvelope{From: id, SessionID: id})
		ctx, cancel := context.WithCancel(slot.ctx)
		t.Cleanup(cancel)
		ps := &peerSession{rootCtx: ctx, cancel: cancel, relayCtrlCh: make(chan []byte, 4), headless: headless}
		if !a.attachPeer(slot, ps) {
			t.Fatal("attach failed")
		}
		return ps
	}
	requester, observer, terminal := join("first", false), join("second", false), join("tool", true)
	read := func(ps *peerSession, id string) {
		t.Helper()
		select {
		case frame := <-ps.relayCtrlCh:
			var s privacyState
			if len(frame) < 2 || frame[0] != 3 || json.Unmarshal(frame[1:], &s) != nil || s.Type != "privacy.state" || s.ID != id || s.Enabled || !s.Complete {
				t.Fatalf("bad privacy state %q", frame)
			}
		case <-time.After(time.Second):
			t.Fatal("privacy state timed out")
		}
	}
	a.sendCurrentPrivacy(requester)
	read(requester, "")
	a.handleControlPacket(requester, []byte(`{"type":"privacy.toggle","enabled":false,"id":"request-1"}`))
	read(requester, "request-1")
	read(observer, "")
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	if len(terminal.relayCtrlCh) != 0 {
		t.Fatal("snapshot leaked to a tool")
	}
}

func TestDirectCandidateInheritsLiveDesktopPrivacy(t *testing.T) {
	a := NewAgent(Config{PrivacyScreen: true})
	attach := func(env signalingEnvelope) (*peerSlot, *peerSession) {
		t.Helper()
		slot := a.reservePeer(context.Background(), env)
		t.Cleanup(slot.cancel)
		ps := &peerSession{rootCtx: slot.ctx, relayCtrlCh: make(chan []byte, 4)}
		if !a.attachPeer(slot, ps) {
			t.Fatal("attach failed")
		}
		return slot, ps
	}
	original, relay := attach(signalingEnvelope{Type: "relay.request", From: "first", SessionID: "relay"})
	slot, candidate := attach(signalingEnvelope{
		Type: "quic.offer", From: "second", SessionID: "direct", Candidate: true,
		CandidatePeer: original.id, CandidateFor: original.session,
	})
	if candidate.handoverFrom != relay {
		t.Fatal("missing relay association")
	}
	candidate.probing.Store(true)
	// Simulate a manual restore after connecting with privacy enabled by default.
	// A probe must not apply the default again or change any physical outputs.
	a.muteFor(slot)
	read := func(enabled bool) {
		t.Helper()
		select {
		case frame := <-candidate.relayCtrlCh:
			var s privacyState
			if len(frame) < 2 || json.Unmarshal(frame[1:], &s) != nil || s.Type != "privacy.state" || s.Enabled != enabled {
				t.Fatalf("unexpected privacy snapshot %q", frame)
			}
		case <-time.After(time.Second):
			t.Fatal("missing privacy snapshot")
		}
	}
	read(false)
	if a.privacyActive.Load() || len(relay.relayCtrlCh) != 0 {
		t.Fatal("probe changed the live desktop's output state")
	}
	// A later output change must be visible when the candidate takes over.
	a.mute.active = true
	a.handleControlPacket(candidate, []byte(`{"type":"stream.promote"}`))
	read(true)
}

func TestEmergencyPrivacyOffRestoresLocalAudio(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	a.privacyActive.Store(true)
	restores := 0
	a.mute = localMute{active: true, restore: func() error { restores++; return nil }}
	previous := privacyOwner.Swap(a)
	defer privacyOwner.Store(previous)
	emergencyPrivacyOff()
	if a.privacyActive.Load() || a.mute.active || restores != 1 {
		t.Fatal("emergency privacy exit did not restore local audio")
	}
}
