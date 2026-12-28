package hostagent

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSessionMonitorAuthenticatesAndDisconnectsOnlyCurrentSession(t *testing.T) {
	dir := t.TempDir()
	a := NewAgent(Config{DeviceID: "fixture", SessionSettings: filepath.Join(dir, "host_config.json")})
	slot := a.reservePeer(context.Background(), signalingEnvelope{From: "controller", SessionID: "current", SourceDevice: "Laptop"})
	defer slot.cancel()
	a.peersMu.Lock()
	slot.peer = &peerSession{cancel: slot.cancel}
	a.peersMu.Unlock()
	defer a.startSessionMonitor()()
	raw, err := os.ReadFile(filepath.Join(dir, "host-sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var descriptor map[string]string
	if err := json.Unmarshal(raw, &descriptor); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: time.Second}
	send := func(method, path, token, body string, want int) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, "http://"+descriptor["addr"]+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		if resp.StatusCode != want {
			t.Fatalf("%s %s returned %d, want %d", method, path, resp.StatusCode, want)
		}
		return resp
	}
	token := descriptor["token"]
	send("GET", "/sessions", "untrusted", "", http.StatusUnauthorized)
	var sessions []monitoredSession
	resp := send("GET", "/sessions", token, "", http.StatusOK)
	if err := json.NewDecoder(resp.Body).Decode(&sessions); err != nil || len(sessions) != 1 || sessions[0].Source != "Laptop" {
		t.Fatalf("session list = %+v: %v", sessions, err)
	}
	send("POST", "/disconnect", token, `{"peer":"controller","session":"stale"}`, http.StatusNotFound)
	if slot.ctx.Err() != nil {
		t.Fatal("stale request disconnected current session")
	}
	send("POST", "/disconnect", token, `{"peer":"controller","session":"current"}`, http.StatusNoContent)
	if slot.ctx.Err() == nil {
		t.Fatal("current session was not canceled")
	}
}
