package hostagent

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gorilla/websocket"
)

func TestManagedAccountScope(t *testing.T) {
	path := filepath.Join(t.TempDir(), "host_config.json")
	a := NewAgent(Config{AccountAccess: true, SessionSettings: path, ServerURL: "https://desk.test/", DeviceID: "desktop"})
	a.token = "xdh1." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"owner","device":"desktop","grant":"hostgrant_fixture"}`)) + ".fixture"
	if a.accountAccessAllowed() {
		t.Fatal("missing settings allowed")
	}
	for _, tc := range []struct {
		allow              bool
		role, server, user string
		want               bool
	}{
		{true, "both", "https://desk.test", "owner", true},
		{true, "host", "https://desk.test", "owner", true},
		{true, "controller", "https://desk.test", "owner", false},
		{true, "pending", "https://desk.test", "owner", false},
		{true, "", "https://desk.test", "owner", false},
		{true, "host", "https://desk.test", "other", false},
		{true, "host", "https://other.test", "owner", false},
		{false, "both", "https://desk.test", "owner", false},
		{true, "host", "https://desk.test", "", false},
	} {
		scope, _ := json.Marshal([]string{tc.server, tc.user})
		cfg, _ := json.Marshal(map[string]any{"desktop_role": tc.role, "account_access_scope": string(scope), "allow_remote_control": tc.allow})
		if err := os.WriteFile(path, cfg, 0600); err != nil {
			t.Fatal(err)
		}
		if a.accountAccessAllowed() != tc.want {
			t.Errorf("permission mismatch for %+v", tc)
		}
	}
	for _, raw := range []string{
		`{"allow_remote_control":true}`,
		`{"allow_remote_control":true,"desktop_role":"both"}`,
		`{"allow_remote_control":true,"account_access_scope":"[\"https://desk.test\",\"owner\"]"}`,
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if a.accountAccessAllowed() {
			t.Error("old settings accepted before approval")
		}
	}
	a.cfg.SessionSettings = ""
	a.cfg.AccountAccess = false
	if a.accountAccessAllowed() {
		t.Fatal("legacy CLI enrolled automatically")
	}
	if err := a.Run(t.Context()); err == nil {
		t.Fatal("agent started without approval")
	}
}

func receiveAccountPairing(t *testing.T, host *websocket.Conn, expected string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string][]byte{"public_key": pub})
	const sid = "pair_0123456789abcdef01234567"
	for _, msg := range []signalingEnvelope{
		{Type: "account.pair.request", From: "viewer", SessionID: "pair_aaaaaaaaaaaaaaaaaaaaaaaa", Payload: payload},
		{Type: "account.pair.request", SessionID: "assist_0123456789abcdef01234567", Payload: payload},
		{Type: "account.pair.request", SessionID: sid, Payload: payload},
	} {
		if err := host.WriteJSON(msg); err != nil {
			t.Fatal(err)
		}
	}
	for {
		var response signalingEnvelope
		if err := host.ReadJSON(&response); err != nil {
			t.Fatal(err)
		}
		if response.Type == "device.privacy" {
			continue
		}
		var packet struct {
			Sealed []byte `json:"sealed"`
		}
		if response.Type != "account.pair.response" || response.SessionID != sid || json.Unmarshal(response.Payload, &packet) != nil || bytes.Contains(response.Payload, []byte(expected)) {
			t.Fatal("unexpected automatic pairing response")
		}
		if _, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, key, packet.Sealed, []byte("XDesk account pairing v1/other")); err == nil {
			t.Fatal("reply accepted for another device")
		}
		raw, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, key, packet.Sealed, []byte("XDesk account pairing v1/host"))
		if err != nil || string(raw) != expected {
			t.Fatal("controller could not open host key")
		}
		return string(raw)
	}
}
