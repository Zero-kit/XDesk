package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
)

// No interactive host login after enrollment. Keep the host grant and local key.
// A failed restart with a mismatched configuration must be recoverable.
func TestUnattendedHostRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "host.db")
	var credential, controller string
	hostKey := endpointkey.Generate()
	for _, step := range []struct {
		name, secret string
		status       int
	}{
		{"enroll", "fixture", 101},
		{"restart", "fixture", 101},
		{"wrong configuration", "different", 401},
		{"restore configuration", "fixture", 101},
	} {
		if !t.Run(step.name, func(t *testing.T) {
			db, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ts := httptest.NewServer(NewServer(Config{JWTSecret: step.secret, SetupDigest: testSetupDigest()}, db))
			defer ts.Close()
			if credential == "" {
				code, login := doJSON(t, "POST", ts.URL+"/api/auth/register", "", map[string]string{
					"setup_token": testSetupToken, "username": "owner", "password": "test-password-fixture",
				})
				if code != 200 {
					t.Fatalf("registration: %d", code)
				}
				owner := login["token"].(string)
				code, _ = doJSON(t, "POST", ts.URL+"/api/devices/register", owner, map[string]any{
					"id": "host", "allow_remote_control": true,
				})
				if code != 200 {
					t.Fatalf("enrollment: %d", code)
				}
				credential = fixtureHostCredential(t, ts.URL, owner, "host")
				code, login = doJSON(t, "POST", ts.URL+"/api/auth/login", "", map[string]string{
					"username": "owner", "password": "test-password-fixture",
				})
				if code != 200 {
					t.Fatalf("controller login: %d", code)
				}
				controller = login["token"].(string)
			}
			conn, res, err := websocket.DefaultDialer.Dial(stream.HostSignalURL(ts.URL, "host"),
				http.Header{"Authorization": {"Bearer " + credential}})
			if conn != nil {
				defer conn.Close()
			}
			if res == nil || res.StatusCode != step.status {
				t.Fatalf("host reconnect expected HTTP %d, got %v (%v)", step.status, res, err)
			}
			if step.status == http.StatusUnauthorized {
				res.Body.Close()
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
			var hello signaling.Message
			if err := conn.ReadJSON(&hello); err != nil || hello.Type != "ws.ready" {
				t.Fatalf("expected host ready: %v", err)
			}
			verifyRestartRelay(t, ts.URL, controller, credential, hostKey, conn)
			if step.name == "restart" {
				// Simulate a dropped host socket. The same process may reconnect
				// using only its saved device credentials.
				next := dialAccountPeer(t, stream.HostSignalURL(ts.URL, "host"), credential)
				defer next.Close()
				verifyRestartRelay(t, ts.URL, controller, credential, hostKey, next)
			}
		}) {
			return
		}
	}
}

// This fixture exercises real account authentication, routing and relay
// encryption. It does not capture a display or inject input into the OS.
func verifyRestartRelay(t *testing.T, base, login, credential, key string, hostSignal *websocket.Conn) {
	t.Helper()
	clientKey := requestFixtureAccess(t, base, login, "host", key, hostSignal)
	controllerSignal := dialAccountPeer(t, stream.ControllerSignalURL(base), login)
	defer controllerSignal.Close()
	const sid = "desktop-restart-fixture"
	dial := func(role, token string) *websocket.Conn {
		t.Helper()
		c, _, err := websocket.DefaultDialer.Dial(stream.RelayURL(base, sid, role), http.Header{"Authorization": {"Bearer " + token}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	ctrl := dial("controller", login)
	defer ctrl.Close()
	if err := controllerSignal.WriteJSON(signaling.Message{Type: "relay.request", To: "host", SessionID: sid}); err != nil {
		t.Fatal(err)
	}
	var msg signaling.Message
	if err := hostSignal.ReadJSON(&msg); err != nil || msg.Type != "relay.request" || msg.SessionID != sid {
		t.Fatalf("relay request after authorization: %s (%v)", msg.Type, err)
	}
	host := dial("host", credential)
	defer host.Close()
	ready := make(chan *relaywire.Conn, 1)
	go func() {
		c, _ := relaywire.Connect(t.Context(), host, sid, true, key)
		ready <- c
	}()
	viewer, err := relaywire.Connect(t.Context(), ctrl, sid, false, clientKey)
	if err != nil {
		t.Fatal(err)
	}
	sender := <-ready
	if sender == nil {
		t.Fatal("host failed relay handshake")
	}
	send := func(source, target *relaywire.Conn, packet []byte) {
		t.Helper()
		_ = target.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err := source.WriteMessage(websocket.BinaryMessage, packet); err != nil {
			t.Fatal(err)
		}
		if kind, got, err := target.ReadMessage(); err != nil || kind != websocket.BinaryMessage || !bytes.Equal(packet, got) {
			t.Fatalf("relay packet %d changed or missing: %v", packet[0], err)
		}
	}
	send(sender, viewer, []byte{stream.RelayVideo, stream.RelayFlagKeyframe, 0, 0, 0, 1, 0, 0, 1, 0x65, 0x80})
	for _, event := range []string{`{"type":"key","vk":65,"down":true}`, `{"type":"key","vk":65,"down":false}`} {
		send(viewer, sender, append([]byte{stream.RelayControl}, event...))
	}
	_ = hostSignal.Close()
	requireRelayClosed(t, viewer)
}
