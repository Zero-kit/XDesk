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
