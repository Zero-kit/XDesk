package signaling

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"xdesk/server/internal/store"
)

func auditHub(t *testing.T) (*Hub, *peer, *peer, *peer) {
	t.Helper()
	return auditHubWithPayload(t, nil)
}

func auditHubWithPayload(t *testing.T, payload json.RawMessage) (*Hub, *peer, *peer, *peer) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.CreateUser(store.User{ID: "owner", Username: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertDevice(store.Device{ID: "mac", UserID: "owner", Name: "Mac", AllowRemoteControl: true}); err != nil {
		t.Fatal(err)
	}
	h := NewHub(st, nil)
	host := &peer{id: "mac", deviceID: "mac", role: "host", userID: "owner"}
	root := &peer{id: "root", role: "controller", userID: "owner", sessionID: "login", sourceDevice: "Windows", remoteIP: "192.0.2.1"}
	next := &peer{id: "next", role: "controller", userID: "owner", sessionID: "login", sourceDevice: "New", remoteIP: "192.0.2.2"}
	for _, p := range []*peer{host, root, next} {
		p.sendCh, p.done = make(chan []byte, 32), make(chan struct{})
		h.registerPeer(p)
	}
	h.relaySignaling(root, Message{Type: "relay.request", To: host.id, SessionID: "relay", Payload: payload})
	return h, host, root, next
}

func auditEntries(t *testing.T, h *Hub, actions ...string) []store.AuditLog {
	t.Helper()
	logs, err := h.store.ListAuditLogs("owner", 50)
	if err != nil || len(logs) != len(actions) {
		t.Fatalf("want %v, got %+v, err=%v", actions, logs, err)
	}
	for i, action := range actions {
		if logs[i].Action != action {
			t.Fatalf("want %v, got %+v", actions, logs)
		}
	}
	return logs
}

func auditProbe(kind string) Message {
	return Message{Type: kind, To: "mac", SessionID: "direct", Candidate: true, CandidateFor: "relay", CandidatePeer: "not-trusted"}
}

func TestControllerAuditFailedCandidate(t *testing.T) {
	h, _, root, next := auditHub(t)
	h.relaySignaling(next, auditProbe("quic.offer"))
	h.relaySignaling(next, auditProbe("rtc.offer"))
	if next.candidateOf == nil || next.candidateOf != root.activeAudit {
		t.Fatal("probe missing its original session")
	}
	h.relaySignaling(next, Message{Type: "rtc.hangup", To: "mac", SessionID: "direct"})
	h.logControllerDisconnect(next, "closed")
	if next.auditSessionID != "" || next.candidateOf != nil || root.activeAudit == nil {
		t.Fatal("probe cleanup affected the wrong session")
	}
	auditEntries(t, h, "session.connect")
	h.logControllerDisconnect(root, "closed")
	auditEntries(t, h, "session.disconnect", "session.connect")
}

func TestControllerAuditHandover(t *testing.T) {
	for kind, mode := range map[string]string{"quic.offer": "QUIC 直连", "rtc.offer": "WebRTC"} {
		t.Run(kind, func(t *testing.T) {
			h, host, root, next := auditHub(t)
			start := root.activeAudit.since
			h.relaySignaling(next, auditProbe(kind))
			var msg Message
			if err := json.Unmarshal([]byte(`{"type":"rtc.hangup","to":"mac","session_id":"relay","successor_session_id":"direct"}`), &msg); err != nil {
				t.Fatal(err)
			}
			h.relaySignaling(root, msg)
			h.logControllerDisconnect(root, "old socket closed")
			if next.activeAudit == nil || next.activeAudit.since != start || next.candidateOf != nil ||
				root.auditSessionID != "" || root.activeAudit != nil || len(h.relays) != 0 {
				t.Fatal("audit ownership or relay cleanup failed")
			}
			if len(host.sendCh) != 3 {
				t.Fatalf("unexpected host message count %d", len(host.sendCh))
			}
			<-host.sendCh // initial relay
			var offer, hangup Message
			if json.Unmarshal(<-host.sendCh, &offer) != nil || offer.CandidatePeer != root.id ||
				json.Unmarshal(<-host.sendCh, &hangup) != nil || hangup.SuccessorSessionID != "" {
				t.Fatal("incorrect host signaling metadata")
			}
			auditEntries(t, h, "session.connect")
			h.relaySignaling(next, Message{Type: "rtc.hangup", To: "mac", SessionID: "direct"})
			h.logControllerDisconnect(next, "closed")
			logs := auditEntries(t, h, "session.disconnect", "session.connect")
			if !strings.Contains(logs[0].Detail, mode) || !strings.Contains(logs[1].Detail, "WS 中转") ||
				logs[0].SourceDevice != root.sourceDevice || logs[0].RemoteIP != root.remoteIP {
				t.Fatalf("incorrect audit details: %+v", logs)
			}
		})
	}
}

func TestControllerAuditInvalidSuccessor(t *testing.T) {
	for _, tc := range []string{"other-login", "other-user", "other-target", "wrong-parent", "legacy-hangup", "ambiguous"} {
		t.Run(tc, func(t *testing.T) {
			h, _, root, next := auditHub(t)
			h.relaySignaling(next, auditProbe("quic.offer"))
			msg := Message{Type: "rtc.hangup", To: "mac", SessionID: "relay", SuccessorSessionID: "direct"}
			switch tc {
			case "other-login":
				next.sessionID = "other"
			case "other-user":
				next.userID = "other"
			case "other-target":
				next.auditTargetID = "other"
			case "wrong-parent":
				next.candidateOf = &controllerAudit{}
			case "legacy-hangup":
				msg.SuccessorSessionID = ""
			case "ambiguous":
				h.registerPeer(&peer{
					id: "sibling", role: next.role, userID: next.userID, sessionID: next.sessionID,
					auditSessionID: next.auditSessionID, auditTargetID: next.auditTargetID,
					candidateOf: next.candidateOf, sendCh: make(chan []byte, 32), done: make(chan struct{}),
				})
			}
			h.relaySignaling(root, msg)
			if next.activeAudit != nil || root.activeAudit != nil {
				t.Fatal("invalid successor received the audit")
			}
			h.logControllerDisconnect(next, "closed")
			logs := auditEntries(t, h, "session.disconnect", "session.connect")
			if !strings.Contains(logs[0].Detail, "WS 中转") {
				t.Fatal("lost the original session mode")
			}
		})
	}
}

func TestControllerAuditWebFallback(t *testing.T) {
	h, _, root, next := auditHub(t)
	h.relaySignaling(next, auditProbe("rtc.offer"))
	h.relaySignaling(root, Message{Type: "rtc.hangup", To: "mac", SessionID: "relay"})
	// A Web candidate can later initiate its own relay on this socket and ID.
	h.relaySignaling(next, Message{Type: "relay.request", To: "mac", SessionID: "direct"})
	h.relaySignaling(next, Message{Type: "relay.request", To: "mac", SessionID: "direct"})
	h.logControllerDisconnect(next, "closed")
	auditEntries(t, h, "session.disconnect", "session.connect", "session.disconnect", "session.connect")
}

func TestControllerAuditConcurrentHangup(t *testing.T) {
	h, _, root, next := auditHub(t)
	h.relaySignaling(next, auditProbe("quic.offer"))
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		h.relaySignaling(root, Message{Type: "rtc.hangup", To: "mac", SessionID: "relay", SuccessorSessionID: "direct"})
	}()
	go func() {
		defer wg.Done()
		h.logControllerDisconnect(next, "closed")
	}()
	wg.Wait()
	auditEntries(t, h, "session.disconnect", "session.connect")
}

func TestControllerAuditHostCleanup(t *testing.T) {
	h, host, root, next := auditHub(t)
	h.relaySignaling(next, auditProbe("rtc.offer"))
	h.relaySignaling(host, Message{Type: "host.disconnect", To: next.id, SessionID: "direct", Purpose: "transport_cleanup"})
	if next.auditSessionID != "" || next.candidateOf != nil {
		t.Fatal("host-retired candidate still eligible for handover")
	}
	h.relaySignaling(host, Message{Type: "host.disconnect", To: root.id, SessionID: "relay"})
	h.relaySignaling(root, Message{Type: "rtc.hangup", To: "mac", SessionID: "relay", SuccessorSessionID: "direct"})
	auditEntries(t, h, "session.disconnect", "session.host_disconnect", "session.connect")
}

func TestControllerAuditRejectsUnboundProbe(t *testing.T) {
	h, host, root, next := auditHub(t)
	next.sessionID = "other"
	h.relaySignaling(next, auditProbe("rtc.offer"))
	next.sessionID = root.sessionID
	h.relaySignaling(root, Message{Type: "rtc.hangup", To: "mac", SessionID: "relay"})
	h.relaySignaling(next, auditProbe("quic.offer"))
	if len(next.sendCh) != 2 || len(host.sendCh) != 2 || next.candidateOf != nil {
		t.Fatal("unbound probe was forwarded")
	}
	auditEntries(t, h, "session.disconnect", "session.connect")
}

func TestControllerAuditSameSessionFallback(t *testing.T) {
	h, _, _, next := auditHub(t)
	for _, kind := range []string{"quic.offer", "rtc.offer", "relay.request"} {
		h.relaySignaling(next, Message{Type: kind, To: "mac", SessionID: "second"})
	}
	h.relaySignaling(next, Message{Type: "rtc.hangup", To: "mac", SessionID: "stale"})
	auditEntries(t, h, "session.connect", "session.connect")
	h.relaySignaling(next, Message{Type: "rtc.hangup", To: "mac", SessionID: "second"})
	logs := auditEntries(t, h, "session.disconnect", "session.connect", "session.connect")
	if !strings.Contains(logs[0].Detail, "WS 中转") || !strings.Contains(logs[1].Detail, "QUIC 直连") {
		t.Fatalf("lost start or end mode: %+v", logs)
	}
}

func TestControllerAuditToolsStaySeparateFromDesktop(t *testing.T) {
	for _, mode := range []string{"files", " Terminal ", "WORKSPACE"} {
		t.Run(mode, func(t *testing.T) {
			payload, _ := json.Marshal(map[string]string{"mode": mode})
			h, host, root, next := auditHubWithPayload(t, payload)
			initial := root.activeAudit
			route := h.relays[forwardKey{root.userID, "relay"}]
			if initial == nil || route == nil {
				t.Fatal("missing tool session")
			}
			for _, kind := range []string{"rtc.offer", "quic.offer"} {
				h.relaySignaling(next, auditProbe(kind))
			}
			if next.candidateOf != nil || len(host.sendCh) != 1 || len(next.sendCh) != 2 {
				t.Fatal("a tool session admitted a desktop probe")
			}
			for _, kind := range []string{"relay.request", "rtc.offer", "quic.offer"} {
				h.relaySignaling(root, Message{Type: kind, To: host.id, SessionID: "relay"})
			}
			if len(host.sendCh) != 1 || root.activeAudit != initial || h.relays[forwardKey{root.userID, "relay"}] != route {
				t.Fatal("a desktop reused the tool identity")
			}
			auditEntries(t, h, "session.connect")
			h.relaySignaling(root, Message{Type: "relay.request", To: host.id, SessionID: "desktop"})
			select {
			case <-route.done:
			default:
				t.Fatal("old relay was not retired")
			}
			entries := auditEntries(t, h, "session.connect", "session.disconnect", "session.connect")
			if !strings.Contains(entries[0].Detail, "发起远程桌面连接") {
				t.Fatal("new desktop missing its own audit")
			}
		})
	}
}

func TestMobileScreenShareRejectsToolSessions(t *testing.T) {
	h, host, _, next := auditHub(t)
	host.mobileHost = true
	for _, mode := range []string{"files", "workspace", "terminal"} {
		payload, _ := json.Marshal(map[string]string{"mode": mode})
		h.relaySignaling(next, Message{Type: "relay.request", To: host.id, SessionID: "tool", Payload: payload})
	}
	if len(host.sendCh) != 1 || len(next.sendCh) != 3 || len(h.relays) != 1 || next.activeAudit != nil {
		t.Fatal("tool request affected the screen share")
	}
	auditEntries(t, h, "session.connect")
	h.relaySignaling(next, Message{Type: "relay.request", To: host.id, SessionID: "share"})
	if len(host.sendCh) != 2 || len(h.relays) != 2 {
		t.Fatal("regular screen share relay was not admitted")
	}
	auditEntries(t, h, "session.connect", "session.connect")
}

func TestControllerRejectsRelayConflictWithoutChangingAudit(t *testing.T) {
	h, host, root, next := auditHub(t)
	key := forwardKey{root.userID, "relay"}
	route := h.relays[key]
	for _, msg := range []Message{
		{Type: "relay.request", To: host.id, SessionID: "relay"},
		{Type: "relay.request", To: host.id, SessionID: " "},
		{Type: "relay.request", To: host.id, SessionID: "unknown", Payload: json.RawMessage(`{"mode":"unknown"}`)},
		{Type: "relay.request", To: host.id, SessionID: "bad", Payload: json.RawMessage(`{"mode":42}`)},
	} {
		h.relaySignaling(next, msg)
	}
	if len(h.relays) != 1 || h.relays[key] != route || len(host.sendCh) != 1 ||
		next.activeAudit != nil || next.auditSessionID != "" || len(next.sendCh) != 4 {
		t.Fatal("rejected request affected a route or its audit")
	}
	auditEntries(t, h, "session.connect")
}

func TestRelayRegistrationAfterHostReplacement(t *testing.T) {
	h, old, root, next := auditHub(t)
	dev, err := h.store.GetDevice(root.userID, old.deviceID)
	if err != nil {
		t.Fatal(err)
	}
	root.expires = time.Now().Add(time.Minute)
	done := h.AuthorizeDesktopRelay(root.userID, root.sessionID, "relay", "controller")
	if done == nil {
		t.Fatal("live route should be authorized")
	}
	// Deterministically interleave replacement between target lookup and
	// trackControllerConnect, before the old read loop has unregistered.
	host := &peer{id: old.id, deviceID: old.deviceID, role: "host", userID: old.userID, sendCh: make(chan []byte, 4)}
	h.registerPeer(host)
	select {
	case <-done:
	default:
		t.Fatal("old relay outlived its host registration")
	}
	req := Message{Type: "relay.request", To: host.id, SessionID: "stale"}
	if code := h.trackControllerConnect(next, old, dev, &req); code != "target_offline" {
		t.Fatalf("stale registration returned %q", code)
	}
	h.relaySignaling(next, auditProbe("rtc.offer"))
	if len(h.relays) != 0 || len(host.sendCh) != 0 || next.activeAudit != nil || next.candidateOf != nil {
		t.Fatal("stale host or retired desktop admitted a connection")
	}
	auditEntries(t, h, "session.connect")
	h.relaySignaling(next, req)
	if len(h.relays) != 1 || h.relays[forwardKey{root.userID, req.SessionID}].host != host {
		t.Fatal("new host could not register the same session")
	}
	auditEntries(t, h, "session.connect", "session.connect")
}

func TestOnlyControllerCanStartDesktop(t *testing.T) {
	h, host, root, _ := auditHub(t)
	for _, kind := range []string{"rtc.offer", "quic.offer", "relay.request"} {
		h.relaySignaling(host, Message{Type: kind, To: root.id, SessionID: "other"})
	}
	if len(root.sendCh) != 0 || len(h.relays) != 1 {
		t.Fatal("offer from a host was forwarded")
	}
	auditEntries(t, h, "session.connect")
}

func TestForegroundOfferRetiresOldRelay(t *testing.T) {
	h, host, root, _ := auditHub(t)
	route := h.relays[forwardKey{root.userID, "relay"}]
	h.relaySignaling(root, Message{Type: "rtc.offer", To: host.id, SessionID: "other"})
	select {
	case <-route.done:
	default:
		t.Fatal("previous foreground relay still open")
	}
	auditEntries(t, h, "session.connect", "session.disconnect", "session.connect")
}

func TestRelayCleanupRequiresLivePeerAndSession(t *testing.T) {
	h, old, root, _ := auditHub(t)
	current := &peer{id: old.id, deviceID: old.deviceID, role: "host", userID: old.userID, sendCh: make(chan []byte, 4)}
	h.registerPeer(current)
	h.relaySignaling(root, Message{Type: "relay.request", To: current.id, SessionID: "relay"})
	key := forwardKey{root.userID, "relay"}
	route := h.relays[key]
	if route == nil || route.host != current {
		t.Fatal("missing replacement relay")
	}
	h.relaySignaling(old, Message{Type: "host.disconnect", To: root.id, SessionID: "relay"})
	h.relaySignaling(root, Message{Type: "rtc.hangup", To: current.id})
	if len(root.sendCh) != 0 || h.relays[key] != route || root.activeAudit == nil {
		t.Fatal("stale host or unbound hangup retired the new relay")
	}
	auditEntries(t, h, "session.connect")
	h.relaySignaling(root, Message{Type: "rtc.hangup", To: current.id, SessionID: "relay"})
	if len(h.relays) != 0 || root.activeAudit != nil {
		t.Fatal("hangup failed to retire relay and audit together")
	}
	auditEntries(t, h, "session.disconnect", "session.connect")
}
