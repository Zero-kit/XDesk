package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/stream"
)

func accountPairingRequest(t *testing.T) (*rsa.PrivateKey, map[string]string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return priv, map[string]string{"public_key": base64.StdEncoding.EncodeToString(der)}
}

func TestAccountPairing(t *testing.T) {
	app, srv := setupTestServer(t)
	post := func(status int, path, token string, body any) map[string]any {
		t.Helper()
		code, res := doJSON(t, "POST", srv.URL+"/api/"+path, token, body)
		if code != status {
			t.Fatalf("%s: got %d want %d", path, code, status)
		}
		return res
	}

	owner := post(200, "auth/register", "", map[string]string{"setup_token": testSetupToken, "username": "owner", "password": "test-password-fixture"})["token"].(string)
	if err := app.store.SetSetting("registration_open", "true"); err != nil {
		t.Fatal(err)
	}
	other := post(200, "auth/register", "", map[string]string{"username": "other", "password": "test-password-fixture"})["token"].(string)
	for _, id := range []string{"pc", "blocked"} {
		post(200, "devices/register", owner, map[string]any{"id": id, "allow_remote_control": id == "pc"})
	}
	token := fixtureHostCredential(t, srv.URL, owner, "pc")
	priv, pub := accountPairingRequest(t)
	const path = "devices/pc/account-pairing"
	post(401, path, "", pub)
	post(403, path, token, pub)
	post(403, path, other, pub)
	post(403, "devices/blocked/account-pairing", owner, pub)
	post(400, path, owner, map[string]string{"public_key": "not-a-key"})
	post(400, path, owner, map[string]string{"public_key": pub["public_key"], "extra": strings.Repeat("x", 1024)})
	post(503, path, owner, pub)

	hostURL := stream.HostSignalURL(srv.URL, "pc")
	for _, old := range []string{"", "account_access=0&", "account_access=1&account_access=1&"} {
		endpoint := strings.Replace(hostURL, "account_access=1&", old, 1)
		conn, res, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": {"Bearer " + token}})
		if conn != nil {
			conn.Close()
		}
		if err == nil || res == nil || res.StatusCode != http.StatusUpgradeRequired {
			t.Fatal("host accepted without explicit account access")
		}
		res.Body.Close()
	}
	post(503, path, owner, pub)
	host := dialAccountPeer(t, hostURL, token)
	ctrl := dialAccountPeer(t, stream.ControllerSignalURL(srv.URL), owner)
	// A controller cannot inject pairing requests into the signaling channel.
	if err := ctrl.WriteJSON(signaling.Message{Type: "account.pair.request", To: "pc", SessionID: "fake"}); err != nil {
		t.Fatal(err)
	}
	key := endpointkey.Generate()
	exchange := func(status int, beforeReply func(*signaling.Message)) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(pub)
		req := httptest.NewRequestWithContext(t.Context(), "POST", "/api/"+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+owner)
		res := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			app.ServeHTTP(res, req)
			close(done)
		}()
		var m signaling.Message
		if err := host.ReadJSON(&m); err != nil || m.Type != "account.pair.request" || !endpointkey.AccountRequestID(m.SessionID) || m.From != "" {
			t.Fatalf("unexpected pairing request: %v", err)
		}
		payload, err := endpointkey.SealAccountPairing(key, "pc", m.Payload)
		if err != nil {
			t.Fatal(err)
		}
		response := signaling.Message{Type: "account.pair.response", SessionID: m.SessionID, Payload: payload}
		if beforeReply != nil {
			beforeReply(&response)
		}
		if err := host.WriteJSON(response); err != nil {
			t.Fatal(err)
		}
		<-done
		if res.Code != status || res.Header().Get("Cache-Control") != "no-store" || strings.Contains(res.Body.String(), key) {
			t.Fatalf("unexpected response for pairing: got %d want %d", res.Code, status)
		}
		return res
	}
	res := exchange(200, nil)
	var response struct {
		Sealed []byte `json:"sealed"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, response.Sealed, []byte("XDesk account pairing v1/pc"))
	if err != nil || string(plain) != key {
		t.Fatal("controller did not receive the host endpoint key")
	}
	claims, err := app.auth.VerifyToken(owner)
	if err != nil {
		t.Fatal(err)
	}
	logs, err := app.store.ListAuditLogs(claims.UserID, 1)
	if err != nil || len(logs) != 1 || logs[0].Action != "device.account_pair" || logs[0].DeviceID != "pc" || logs[0].Detail != "" {
		t.Fatal("missing account pairing audit")
	}
	exchange(502, func(msg *signaling.Message) { msg.Payload = json.RawMessage(`{"sealed":"invalid"}`) })
	exchange(401, func(*signaling.Message) {
		if err := app.store.DeleteSession(claims.UserID, claims.SessionID); err != nil {
			t.Fatal(err)
		}
	})
}

func dialAccountPeer(t *testing.T, endpoint, credential string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": {"Bearer " + credential}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var msg signaling.Message
	if err = conn.ReadJSON(&msg); err != nil || msg.Type != "ws.ready" {
		t.Fatalf("host ready: %v", err)
	}
	return conn
}

// Two independent logins can each act as controller and host. Turning off
// incoming control on one computer must not disable its outgoing access.
func TestSameAccountControlBothDirections(t *testing.T) {
	_, srv := setupTestServer(t)
	request := func(method, path, token string, body any) map[string]any {
		t.Helper()
		status, data := doJSON(t, method, srv.URL+"/api/"+path, token, body)
		if status != http.StatusOK {
			t.Fatalf("%s: %d", path, status)
		}
		return data
	}
	login := map[string]string{"setup_token": testSetupToken, "username": "owner", "password": "test-password-fixture"}
	first := request("POST", "auth/register", "", login)["token"].(string)
	delete(login, "setup_token")
	second := request("POST", "auth/login", "", login)["token"].(string)
	if first == second {
		t.Fatal("independent logins required")
	}
	type computer struct {
		id, login, key string
		host           *websocket.Conn
	}
	join := func(id, session string) computer {
		t.Helper()
		request("POST", "devices/register", session, map[string]any{"id": id, "allow_remote_control": true})
		grant := fixtureHostCredential(t, srv.URL, session, id)
		return computer{id, session, endpointkey.Generate(), dialAccountPeer(t, stream.HostSignalURL(srv.URL, id), grant)}
	}
	a, b := join("laptop", first), join("workstation", second)
	connect := func(from, to computer) {
		t.Helper()
		if got := requestFixtureAccess(t, srv.URL, from.login, to.id, to.key, to.host); got != to.key || got == from.key {
			t.Fatalf("%s to %s: wrong host", from.id, to.id)
		}
	}
	connect(a, b)
	connect(b, a)
	request("PATCH", "devices/"+a.id, a.login, map[string]bool{"allow_remote_control": false})
	if _, err := stream.RequestAccountKey(t.Context(), srv.URL, b.login, a.id); err != stream.ErrAccountAccessDenied {
		t.Fatalf("paused host: %v", err)
	}
	connect(a, b)
}

func requestFixtureAccess(t *testing.T, baseURL, login, device, hostKey string, host *websocket.Conn) string {
	t.Helper()
	type result struct {
		key string
		err error
	}
	done := make(chan result, 1)
	go func() {
		key, err := stream.RequestAccountKey(t.Context(), baseURL, login, device)
		done <- result{key, err}
	}()
	var msg signaling.Message
	for msg.Type != "account.pair.request" {
		if err := host.ReadJSON(&msg); err != nil {
			t.Fatal(err)
		}
	}
	payload, err := endpointkey.SealAccountPairing(hostKey, device, msg.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.WriteJSON(signaling.Message{Type: "account.pair.response", SessionID: msg.SessionID, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	return got.key
}
