package main

import (
	"net/http"
	"strings"
	"testing"
	"time"
	"xdesk/server/internal/relaywire"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
)

func TestIdleSignalingClosesOnTokenExpiration(t *testing.T) {
	app, server := setupTestServer(t)
	code, account := doJSON(t, "POST", server.URL+"/api/auth/register", "", map[string]string{"setup_token": testSetupToken, "username": "expiry-fixture", "password": "test-password-fixture"})
	if code != http.StatusOK {
		t.Fatalf("register: %d", code)
	}
	user := account["user"].(map[string]any)["id"].(string)
	const id = "fixture-short-session"
	now := time.Now()
	token, err := app.auth.SignToken(auth.Claims{UserID: user, SessionID: id, ExpiresAt: now.Add(2 * time.Second).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.store.CreateSession(store.Session{ID: id, UserID: user, TokenHash: auth.HashToken(token), CreatedAt: now.Unix(), LastSeenAt: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	conn, _, err := websocket.DefaultDialer.Dial(stream.ControllerSignalURL(server.URL), http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(now.Add(4 * time.Second))
	var ready signaling.Message
	if err := conn.ReadJSON(&ready); err != nil || ready.Type != "ws.ready" || ready.To == "" {
		t.Fatalf("signaling handshake: %v %v", ready, err)
	}
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("expected the idle signaling connection to close")
	} else if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
		t.Fatal("signaling remained open after the token expired")
	}
}

func TestDesktopRelayUsesLiveSignalingRoute(t *testing.T) {
	_, server := setupTestServer(t)
	exerciseDesktopRelay(t, server.URL, server.URL, websocket.DefaultDialer)
}

func exerciseDesktopRelay(t *testing.T, hostURL, controllerURL string, dialer *websocket.Dialer) {
	t.Helper()
	r := startDesktopRelay(t, hostURL, controllerURL, dialer)
	status, _ := doJSON(t, "PATCH", hostURL+"/api/devices/relay-fixture-host", r.controllerToken, map[string]bool{"allow_remote_control": false})
	if status != http.StatusOK {
		t.Fatalf("disable remote control: %d", status)
	}
	requireRelayClosed(t, r.controller)
}

type desktopRelayFixture struct {
	hostSignal, controllerSignal *websocket.Conn
	host, controller             *relaywire.Conn
	controllerToken              string
	user, parent                 string
}

func startDesktopRelay(t *testing.T, hostURL, controllerURL string, dialer *websocket.Dialer) desktopRelayFixture {
	t.Helper()
	r := startRelayFixture(t, hostURL, controllerURL, dialer, "desktop-fixture", "desktop-fixture", nil)
	// One live connection must preserve codec and dynamic range flags,
	// including the transition back to SDR.
	for _, frame := range [][]byte{
		{2, 127, 1},
		{1, 5, 0, 0, 0, 1, 10, 1, 0, 0x32, 1, 0x10},
		{1, 3 | stream.RelayFlagHDR10, 0, 0, 0, 2, 0, 0, 1, 0x26, 1, 0x80},
		{1, 1, 0, 0, 0, 3, 0, 0, 1, 0x65, 0x80},
	} {
		if err := r.host.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			t.Fatal(err)
		}
		if _, got, err := r.controller.ReadMessage(); err != nil || string(got) != string(frame) {
			t.Fatalf("authorized relay did not forward the fixture: %v %v", got, err)
		}
	}
	return r
}

func startRelayFixture(t *testing.T, hostURL, controllerURL string, dialer *websocket.Dialer, session, scope string, payload []byte) desktopRelayFixture {
	t.Helper()
	request := func(method, path, token string, body any) map[string]any {
		t.Helper()
		status, data := doJSON(t, method, hostURL+path, token, body)
		if status != http.StatusOK {
			t.Fatalf("%s %s: %d %v", method, path, status, data)
		}
		return data
	}
	credentials := map[string]string{"username": "relay-fixture", "password": "test-password-fixture"}
	credentials["setup_token"] = testSetupToken
	account := request("POST", "/api/auth/register", "", credentials)
	delete(credentials, "setup_token")
	owner := account["token"].(string)
	controllerToken := request("POST", "/api/auth/login", "", credentials)["token"].(string)
	request("POST", "/api/devices/register", owner, map[string]string{"id": "relay-fixture-host", "name": "Relay fixture"})
	hostToken := fixtureHostCredential(t, hostURL, owner, "relay-fixture-host")
	request("POST", "/api/devices/register", owner, map[string]string{"id": "unrelated-host"})
	otherHost := fixtureHostCredential(t, hostURL, owner, "unrelated-host")
	base := "ws" + strings.TrimPrefix(hostURL, "http")
	dial := func(endpoint, token string) *websocket.Conn {
		t.Helper()
		conn, _, err := dialer.Dial(endpoint, http.Header{"Authorization": {"Bearer " + token}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(7 * time.Second))
		return conn
	}
	route := base + "/ws/relay?session_id=" + session + "&role="
	hostSignal := dial(stream.HostSignalURL(hostURL, "relay-fixture-host"), hostToken)
	controllerSignal := dial(stream.ControllerSignalURL(controllerURL), controllerToken)
	var parent string
	for _, conn := range []*websocket.Conn{hostSignal, controllerSignal} {
		var ready signaling.Message
		if err := conn.ReadJSON(&ready); err != nil || ready.Type != "ws.ready" || ready.To == "" {
			t.Fatalf("signaling handshake: %v %v", ready, err)
		}
		if conn == controllerSignal {
			parent = ready.To
		}
	}
	requireForbidden := func(token string) {
		t.Helper()
		conn, response, err := dialer.Dial(route+"host", http.Header{"Authorization": {"Bearer " + token}})
		if conn != nil {
			_ = conn.Close()
		}
		if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
			t.Fatalf("unexpected host relay authorization: %v %v", response, err)
		}
	}
	requireForbidden(hostToken)
	controller := dial(stream.RelayURL(controllerURL, session, "controller"), controllerToken)
	if err := controllerSignal.WriteJSON(signaling.Message{Type: "relay.request", To: "relay-fixture-host", SessionID: session, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	for {
		var signal signaling.Message
		if err := hostSignal.ReadJSON(&signal); err != nil {
			t.Fatal(err)
		}
		if signal.Type == "relay.request" {
			break
		}
	}
	requireForbidden(otherHost)
	host := dial(route+"host", hostToken)
	hostCh := make(chan *relaywire.Conn, 1)
	go func() {
		c, _ := relaywire.Connect(t.Context(), host, scope, true, relayTestPairingKey)
		hostCh <- c
	}()
	receiver, err := relaywire.Connect(t.Context(), controller, scope, false, relayTestPairingKey)
	if err != nil {
		t.Fatal(err)
	}
	sender := <-hostCh
	if sender == nil {
		t.Fatal("host handshake")
	}
	return desktopRelayFixture{
		hostSignal: hostSignal, controllerSignal: controllerSignal, host: sender, controller: receiver,
		controllerToken: controllerToken, user: account["user"].(map[string]any)["id"].(string), parent: parent,
	}
}

func requireRelayClosed(t *testing.T, controller *relaywire.Conn) {
	t.Helper()
	_ = controller.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := controller.ReadMessage(); err == nil {
		t.Fatal("retired relay remained active")
	} else if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
		t.Fatal("retired relay did not close promptly")
	}
}

func TestPrivateDesktopRelayHandover(t *testing.T) {
	app, server := setupTestServer(t)
	r := startDesktopRelay(t, server.URL, server.URL, websocket.DefaultDialer)
	const device, relayID = "relay-fixture-host", "desktop-fixture"
	write := func(conn *websocket.Conn, msg signaling.Message) {
		t.Helper()
		if err := conn.WriteJSON(msg); err != nil {
			t.Fatal(err)
		}
	}
	// Use the host's ordered signaling stream as a barrier. Relay retirement
	// and audit writes must be complete before it sees the forwarded hangup.
	expect := func(kind, session string) signaling.Message {
		t.Helper()
		var got signaling.Message
		if err := r.hostSignal.ReadJSON(&got); err != nil || got.Type != kind || got.SessionID != session {
			t.Fatalf("expected %s for %s, got %+v, err=%v", kind, session, got, err)
		}
		return got
	}
	privacy := true
	write(r.hostSignal, signaling.Message{Type: "device.privacy", PrivacyActive: &privacy})
	write(r.hostSignal, signaling.Message{Type: "ping"})
	expect("pong", "")
	checkSession := func(ended bool) {
		t.Helper()
		if online, active := app.hub.HostPresence(r.user, device); !online || !active {
			t.Fatal("lost the host's privacy state")
		}
		logs, err := app.store.ListAuditLogs(r.user, 50)
		if err != nil {
			t.Fatal(err)
		}
		var opened, closed int
		for _, entry := range logs {
			switch entry.Action {
			case "session.connect":
				opened++
			case "session.disconnect":
				closed++
				if !strings.Contains(entry.Detail, "WebRTC") {
					t.Fatalf("ended on the wrong route: %s", entry.Detail)
				}
			}
		}
		if opened != 1 || closed > 1 || (closed == 1) != ended {
			t.Fatalf("ended=%t, got %d connects and %d disconnects", ended, opened, closed)
		}
	}
	checkSession(false)

	probe := func(kind, id string) *websocket.Conn {
		t.Helper()
		conn, err := stream.DialSignaling(t.Context(), stream.ControllerSignalURL(server.URL), r.controllerToken)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		write(conn, signaling.Message{Type: kind, To: device, SessionID: id, Candidate: true, CandidateFor: relayID, CandidatePeer: "untrusted"})
		got := expect(kind, id)
		if !got.Candidate || got.CandidatePeer != r.parent || got.CandidateFor != relayID || got.From == "" || got.From == r.parent {
			t.Fatalf("probe not bound to the original socket: %+v", got)
		}
		return conn
	}
	// An unsuccessful direct attempt must leave the original media socket live.
	failed := probe("quic.offer", "failed")
	write(failed, signaling.Message{Type: "rtc.hangup", To: device, SessionID: "failed"})
	expect("rtc.hangup", "failed")
	frame := []byte{1, 1, 0, 0, 0, 4, 0, 0, 1, 0x65, 0x80}
	if err := r.host.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		t.Fatal(err)
	}
	if _, got, err := r.controller.ReadMessage(); err != nil || string(got) != string(frame) {
		t.Fatalf("failed probe interrupted the relay: %x %v", got, err)
	}
	checkSession(false)
	successor := probe("rtc.offer", "direct")
	write(r.controllerSignal, signaling.Message{Type: "rtc.hangup", To: device, SessionID: relayID, SuccessorSessionID: "direct"})
	if got := expect("rtc.hangup", relayID); got.SuccessorSessionID != "" {
		t.Fatal("hub-only successor ID escaped to the host")
	}
	requireRelayClosed(t, r.controller)
	requireRelayClosed(t, r.host)
	checkSession(false)
	write(successor, signaling.Message{Type: "rtc.hangup", To: device, SessionID: "direct"})
	expect("rtc.hangup", "direct")
	checkSession(true)
}

func TestSignalingRequiresExactlyOneRole(t *testing.T) {
	_, server := setupTestServer(t)
	code, account := doJSON(t, "POST", server.URL+"/api/auth/register", "", map[string]string{"setup_token": testSetupToken, "username": "protocol-check", "password": "test-password-fixture"})
	if code != http.StatusOK {
		t.Fatalf("register: %d", code)
	}
	token := account["token"].(string)
	base := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws?"
	for _, query := range []string{"", "role=unknown", "role=controller&role=host", "role=host"} {
		conn, response, err := websocket.DefaultDialer.Dial(base+query, http.Header{"Authorization": {"Bearer " + token}})
		if conn != nil {
			_ = conn.Close()
		}
		if response != nil {
			_ = response.Body.Close()
		}
		if err == nil || response == nil || response.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid protocol query %q: %v %v", query, response, err)
		}
	}
}

const relayTestPairingKey = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
