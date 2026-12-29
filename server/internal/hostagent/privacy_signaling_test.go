package hostagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestDevicePrivacySignaling(t *testing.T) {
	a := NewAgent(Config{})
	accepted := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		accepted <- conn
	}))
	defer server.Close()
	connect := func() *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		peer := <-accepted
		t.Cleanup(func() { conn.Close(); peer.Close() })
		a.attachSignaling(conn)
		return peer
	}
	read := func(peer *websocket.Conn, want bool) {
		t.Helper()
		_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
		var msg struct {
			Type   string `json:"type"`
			Active *bool  `json:"privacy_active"`
		}
		if err := peer.ReadJSON(&msg); err != nil {
			t.Fatal(err)
		}
		if msg.Type != "device.privacy" || msg.Active == nil || *msg.Active != want {
			t.Fatalf("want explicit privacy_active=%t, got %+v", want, msg)
		}
	}
	peer := connect()
	read(peer, false)

	// A stalled writer must neither block outputMu nor leave behind a
	// backlog of old values that a reconnected server could observe.
	a.wsMu.Lock()
	done := make(chan struct{})
	go func() {
		a.outputMu.Lock()
		for i := 0; i < 101; i++ {
			a.setPrivacyActive(i%2 == 0)
		}
		a.outputMu.Unlock()
		close(done)
	}()
	select {
	case <-done:
		a.wsMu.Unlock()
	case <-time.After(2 * time.Second):
		a.wsMu.Unlock()
		t.Fatal("privacy change blocked on signaling")
	}
	read(peer, true)
	a.setPrivacyActive(true)
	a.setPrivacyActive(false)
	read(peer, false)
	a.setPrivacyActive(true)
	read(peer, true)
	peer = connect()
	read(peer, true)
	a.setPrivacyActive(false)
	read(peer, false)

	// Force a local write failure before the read-loop cleanup runs.
	a.wsMu.Lock()
	_ = a.ws.Close()
	a.privacyActive.Store(true)
	a.sendDevicePrivacyLocked(false)
	conn, cached := a.ws, a.wsPrivacy
	a.wsMu.Unlock()
	if conn != nil || cached {
		t.Fatalf("failed write retained a connection or changed the cached value: %p, %t", conn, cached)
	}
	read(connect(), true)
}

func TestPrivacyPreviewBoundToSignalingRequest(t *testing.T) {
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/devices/host-test/preview" || r.Header.Get("Content-Type") != "image/jpeg" {
			t.Errorf("bad preview request %s %s", r.Method, r.URL)
		}
		requests <- r.Header.Get("X-XDesk-Preview-Request")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	a := NewAgent(Config{ServerURL: server.URL, DeviceID: "host-test"})
	captures := 0
	capture := func(int) ([]byte, error) { captures++; return []byte("jpeg"), nil }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.capturePreviewRequest(ctx, "stale", capture)
	a.capturePreviewRequest(context.Background(), "", capture)
	a.capturePreviewRequest(context.Background(), "preview-1", capture)
	if captures != 1 || len(requests) != 1 || <-requests != "preview-1" {
		t.Fatalf("unexpected capture or missing request binding, captures=%d", captures)
	}
	a.capturePreviewRequest(context.Background(), "canceled", func(int) ([]byte, error) {
		a.previewMu.Lock()
		a.previewCancel()
		a.previewMu.Unlock()
		return []byte("jpeg"), nil
	})
	if len(requests) != 0 {
		t.Fatal("preview uploaded after cancellation")
	}
}

func TestDevicePowerQuiescesSessionsAndRestoresOutput(t *testing.T) {
	a := NewAgent(Config{})
	ctx := t.Context()
	slot := a.reservePeer(ctx, signalingEnvelope{From: "controller", SessionID: "active"})
	a.privacyActive.Store(true)
	restored := false
	a.mute = localMute{active: true, restore: func() error { restored = true; return nil }}
	if !a.prepareDevicePower() || !restored || a.privacyActive.Load() || slot.ctx.Err() == nil {
		t.Fatal("power preparation did not cancel the session and restore the output")
	}
	if a.prepareDevicePower() || a.reservePeer(ctx, signalingEnvelope{From: "controller", SessionID: "new"}) != nil {
		t.Fatal("power preparation admitted a second command or session")
	}
}
