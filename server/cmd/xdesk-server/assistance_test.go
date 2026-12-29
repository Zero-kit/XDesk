package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/stream"
)

func TestAssistanceCrossAccountSingleUse(t *testing.T) {
	app, srv := setupTestServer(t)
	request := func(want int, method, path, token string, body any) map[string]any {
		t.Helper()
		status, res := doJSON(t, method, srv.URL+"/api/"+path, token, body)
		if status != want {
			t.Fatalf("%s %s: got %d want %d", method, path, status, want)
		}
		return res
	}
	owner := request(200, "POST", "auth/register", "", map[string]string{"setup_token": testSetupToken, "username": "owner", "password": "test-password-fixture"})["token"].(string)
	if err := app.store.SetSetting("registration_open", "true"); err != nil {
		t.Fatal(err)
	}
	helper := request(200, "POST", "auth/register", "", map[string]string{"username": "helper", "password": "test-password-fixture"})["token"].(string)
	request(200, "POST", "devices/register", owner, map[string]any{"id": "pc", "allow_remote_control": true})
	host := request(200, "POST", "devices/pc/host-credential", owner, nil)["token"].(string)
	const path = "devices/pc/assistance"
	request(409, "POST", path, owner, nil)
	dial := func(url, token string) *websocket.Conn {
		t.Helper()
		c, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Authorization": {"Bearer " + token}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetReadDeadline(time.Now().Add(7 * time.Second))
		return c
	}
	read := func(c *websocket.Conn, kind string) signaling.Message {
		t.Helper()
		for {
			var m signaling.Message
			if err := c.ReadJSON(&m); err != nil {
				t.Fatal(err)
			}
			if m.Type == kind {
				return m
			}
		}
	}
	hs := dial(stream.HostSignalURL(srv.URL, "pc")+"&assistance=1", host)
	cs := dial(stream.ControllerSignalURL(srv.URL), helper)
	read(hs, "ws.ready")
	read(cs, "ws.ready")
	request(403, "POST", path, host, nil)
	request(409, "POST", path, helper, nil)
	invite := func() string { return request(200, "POST", path, owner, nil)["code"].(string) }
	const session = "assist_1234567890abcdef"
	send := func(code string) {
		t.Helper()
		data, _ := json.Marshal(map[string]string{"code": code, "mode": "terminal"})
		if err := cs.WriteJSON(signaling.Message{Type: "relay.request", To: "assistance", SessionID: session, Payload: data}); err != nil {
			t.Fatal(err)
		}
	}
	old := invite()
	code := invite()
	send(old)
	read(cs, "rtc.error")
	send(code)
	m := read(hs, "relay.request")
	if m.SessionID != session || m.To != "pc" || len(m.Payload) != 0 || m.From == "" {
		t.Fatal("unsanitized request")
	}
	send(code)
	read(cs, "rtc.error")
	// The grant authorizes only the named host credential and helper login.
	route := stream.RelayURL(srv.URL, session, "host")
	c, res, err := websocket.DefaultDialer.Dial(route, http.Header{"Authorization": {"Bearer " + helper}})
	if c != nil {
		_ = c.Close()
	}
	if err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatal("helper authorized as host")
	}
	ctrl := dial(stream.RelayURL(srv.URL, session, "controller"), helper)
	sender := dial(route, host)
	ready := make(chan *relaywire.Conn, 1)
	go func() { c, _ := relaywire.Connect(t.Context(), sender, session, true, relayTestPairingKey); ready <- c }()
	receiver, err := relaywire.Connect(t.Context(), ctrl, session, false, relayTestPairingKey)
	if err != nil {
		t.Fatal(err)
	}
	tx := <-ready
	if tx == nil {
		t.Fatal("host key exchange failed")
	}
	frame := []byte{1, 5, 0, 0, 0, 1, 10, 1, 0, 0, 0x32, 1, 0x10}
	if err := tx.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		t.Fatal(err)
	}
	if _, got, err := receiver.ReadMessage(); err != nil || string(got) != string(frame) {
		t.Fatalf("relay frame %v %v", got, err)
	}
	request(200, "DELETE", path, owner, nil)
	requireRelayClosed(t, receiver)
	read(cs, "host.disconnect")
	read(hs, "rtc.hangup")
	send(code)
	read(cs, "rtc.error")
}
