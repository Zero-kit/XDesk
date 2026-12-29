package hostagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestSessionMonitorCanReadWhilePeerCloses(t *testing.T) {
	a := NewAgent(Config{})
	slot := a.reservePeer(t.Context(), signalingEnvelope{From: "controller", SessionID: "current"})
	defer slot.cancel()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	if !a.attachPeer(slot, &peerSession{pc: pc, rootCtx: slot.ctx, cancel: slot.cancel}) {
		_ = pc.Close()
		t.Fatal("could not attach peer")
	}
	closed := make(chan error, 1)
	go func() { closed <- pc.Close() }()
	for range 100 {
		out := httptest.NewRecorder()
		a.monitorSessions(out, httptest.NewRequest(http.MethodGet, "/sessions", nil))
		if out.Code != http.StatusOK || strings.TrimSpace(out.Body.String()) != "[]" {
			t.Fatalf("monitor returned a peer that never connected: %d %s", out.Code, out.Body.String())
		}
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}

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
