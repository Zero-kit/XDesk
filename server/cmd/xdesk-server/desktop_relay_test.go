package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/store"
)

func TestIdleSignalingClosesOnTokenExpiration(t *testing.T) {
	app, server := setupTestServer(t)
	code, account := doJSON(t, "POST", server.URL+"/api/auth/register", "", map[string]string{"username": "expiry-fixture", "password": "test-password"})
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
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws?role=controller", http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(now.Add(4 * time.Second))
	var ready signaling.Message
	if err := conn.ReadJSON(&ready); err != nil || ready.Type != "ws.ready" {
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
	request := func(method, path, token string, body any) map[string]any {
		t.Helper()
		status, data := doJSON(t, method, server.URL+path, token, body)
		if status != http.StatusOK {
			t.Fatalf("%s %s: %d %v", method, path, status, data)
		}
		return data
	}
	credentials := map[string]string{"username": "relay-fixture", "password": "test-password"}
	hostToken := request("POST", "/api/auth/register", "", credentials)["token"].(string)
	controllerToken := request("POST", "/api/auth/login", "", credentials)["token"].(string)
	request("POST", "/api/devices/register", hostToken, map[string]string{"id": "relay-fixture-host", "name": "Relay fixture"})
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	dial := func(path, token string) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial(base+path, http.Header{"Authorization": {"Bearer " + token}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(7 * time.Second))
		return conn
	}
	const route = "/ws/relay?session_id=desktop-fixture&role="
	hostSignal := dial("/ws?role=host&device_id=relay-fixture-host", hostToken)
	controllerSignal := dial("/ws?role=controller", controllerToken)
	for _, conn := range []*websocket.Conn{hostSignal, controllerSignal} {
		var ready signaling.Message
		if err := conn.ReadJSON(&ready); err != nil || ready.Type != "ws.ready" {
			t.Fatalf("signaling handshake: %v %v", ready, err)
		}
	}
	requireForbidden := func(token string) {
		t.Helper()
		conn, response, err := websocket.DefaultDialer.Dial(base+route+"host", http.Header{"Authorization": {"Bearer " + token}})
		if conn != nil {
			_ = conn.Close()
		}
		if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
			t.Fatalf("unexpected host relay authorization: %v %v", response, err)
		}
	}
	requireForbidden(hostToken)
	controller := dial(route+"controller", controllerToken)
	if err := controllerSignal.WriteJSON(signaling.Message{Type: "relay.request", To: "relay-fixture-host", SessionID: "desktop-fixture"}); err != nil {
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
	requireForbidden(controllerToken)
	host := dial(route+"host", hostToken)
	frame := []byte{2, 127, 1}
	if err := host.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		t.Fatal(err)
	}
	if _, got, err := controller.ReadMessage(); err != nil || string(got) != string(frame) {
		t.Fatalf("authorized relay did not forward the fixture: %v %v", got, err)
	}
	request("PATCH", "/api/devices/relay-fixture-host", hostToken, map[string]bool{"allow_remote_control": false})
	_ = controller.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := controller.ReadMessage(); err == nil {
		t.Fatal("relay remained active after remote control was disabled")
	} else if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
		t.Fatal("relay did not close promptly after permission was revoked")
	}
}
