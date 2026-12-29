package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/hostcredential"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/stream"
)

func fixtureHostCredential(t *testing.T, server, owner, device string) string {
	t.Helper()
	token, err := hostcredential.Exchange(t.Context(), server, device, owner)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestIndependentHostCredential(t *testing.T) {
	s, ts := setupTestServer(t)
	request := func(want int, method, path, token string, body any) map[string]any {
		t.Helper()
		code, data := doJSON(t, method, ts.URL+"/api/"+path, token, body)
		if code != want {
			t.Fatalf("%s %s: status %d, want %d", method, path, code, want)
		}
		return data
	}
	login := map[string]string{"username": "owner", "password": "strong test password"}
	login["setup_token"] = testSetupToken
	user := request(200, "POST", "auth/register", "", login)["token"].(string)
	delete(login, "setup_token")
	for _, id := range []string{"a", "b"} {
		request(200, "POST", "devices/register", user, map[string]any{"id": id, "allow_remote_control": id == "a"})
	}
	request(403, "POST", "devices/b/host-credential", user, nil)
	issue := func() string { return request(200, "POST", "devices/a/host-credential", user, nil)["token"].(string) }
	device := issue()
	if device != issue() || !auth.IsHostCredential(device) {
		t.Fatal("reopening the desktop rotated a live credential")
	}
	if _, err := s.auth.VerifyToken(device); err == nil {
		t.Fatal("host grant accepted as a login")
	}
	grant, err := s.auth.VerifyHostCredential(device)
	if err != nil || grant.HostDeviceID != "a" || grant.IsAdmin || grant.ExpiresAt < time.Now().Add(31*24*time.Hour).Unix() {
		t.Fatal("invalid host claims")
	}
	for _, route := range []string{"GET admin/users", "GET devices", "POST auth/ws-ticket", "DELETE devices/b/host-credential", "DELETE devices/a", "POST devices/b/preview", "POST devices/a/host-credential", "GET devices/a/preview", "PATCH devices/a"} {
		method, path, _ := strings.Cut(route, " ")
		request(403, method, path, device, nil)
	}
	request(403, "POST", "devices/register", device, map[string]string{"id": "b"})
	request(403, "POST", "devices/register", device, map[string]any{"id": "a", "allow_remote_control": true})
	request(200, "POST", "devices/register", device, map[string]string{"id": "a", "os": "linux"})
	request(200, "GET", "ice", device, nil)
	request(401, "GET", "ice", device+"x", nil)
	c, err := s.auth.VerifyToken(user)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.store.DeleteSession(c.UserID, c.SessionID); err != nil {
		t.Fatal(err)
	}
	request(401, "GET", "ice", user, nil)
	request(200, "GET", "ice", device, nil)
	user = request(200, "POST", "auth/login", "", login)["token"].(string)

	dial := func(endpoint, credential string, want int) *websocket.Conn {
		t.Helper()
		headers := http.Header{}
		if credential != "" {
			headers.Set("Authorization", "Bearer "+credential)
		}
		conn, res, err := websocket.DefaultDialer.Dial(endpoint, headers)
		if res == nil || res.StatusCode != want {
			t.Fatalf("dial: expected status %d, got %v %v", want, res, err)
		}
		if conn != nil {
			t.Cleanup(func() { conn.Close() })
		}
		return conn
	}
	for _, endpoint := range []string{
		stream.HostSignalURL(ts.URL, "a"),
		stream.RelayURL(ts.URL, "test", "host"),
		stream.RelayURL(ts.URL, "hl_pf_test", "host"),
	} {
		dial(endpoint, user, http.StatusUnauthorized)
		ticket := request(200, "POST", "auth/ws-ticket", user, nil)["ticket"].(string)
		dial(endpoint+"&ticket="+ticket, "", http.StatusUnauthorized)
		dial(endpoint+"&role=controller", device, http.StatusBadRequest)
	}
	dial(stream.ControllerSignalURL(ts.URL), device, 401)
	dial(stream.HostSignalURL(ts.URL, "b"), device, 401)
	dial(stream.RelayURL(ts.URL, "test", "controller"), device, 401)
	host := dial(stream.HostSignalURL(ts.URL, "a"), device, 101)
	host.SetReadDeadline(time.Now().Add(2 * time.Second))
	var msg signaling.Message
	if err := host.ReadJSON(&msg); err != nil || msg.Type != "ws.ready" {
		t.Fatalf("host ready: %v", err)
	}
	request(200, "DELETE", "devices/a/host-credential", user, nil)
	if _, _, err = host.ReadMessage(); err == nil {
		t.Fatal("revoked host is still connected")
	} else if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
		t.Fatal("revocation did not close signaling")
	}
	request(401, "GET", "ice", device, nil)
	request(403, "POST", "devices/a/host-credential", user, nil)
	request(200, "PATCH", "devices/a", user, map[string]bool{"allow_remote_control": true})
	next := issue()
	if next == device {
		t.Fatal("re-enabled grant resurrected revoked credential")
	}
	request(401, "GET", "ice", device, nil)
	request(200, "DELETE", "devices/a/host-credential", next, nil)
	request(401, "GET", "ice", next, nil)
	request(200, "PATCH", "devices/a", user, map[string]bool{"allow_remote_control": true})
	last := issue()
	if s.store.RetireHostGrant(c.UserID, "a", grant.SessionID) == nil {
		t.Fatal("stale grant retired a later enrollment")
	}
	request(200, "GET", "ice", last, nil)
	request(200, "DELETE", "devices/a", user, nil)
	request(401, "GET", "ice", last, nil)
}
