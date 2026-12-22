package viewer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestViewOnlySuspendsInputAndRestoresCursorPreference(t *testing.T) {
	frames := make(chan []byte, 16)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			frames <- raw
		}
	}))
	defer httpServer.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	s := NewSession(Config{ClipboardEnabled: true}, Callbacks{})
	s.transportMode = "ws-relay"
	s.relayWS = conn
	s.connected.Store(true)
	next := func(want string) map[string]any {
		t.Helper()
		select {
		case packet := <-frames:
			if len(packet) < 2 || packet[0] != 0x03 {
				t.Fatalf("expected %s control packet, got %x", want, packet)
			}
			var msg map[string]any
			if err := json.Unmarshal(packet[1:], &msg); err != nil || msg["type"] != want {
				t.Fatalf("expected %s, got %v (%v)", want, msg, err)
			}
			return msg
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for %s", want)
			return nil
		}
	}
	s.SendKey(0x11, true)
	s.SendMouseButtonRel(0, true)
	next("key")
	next("mb")
	s.SetViewOnly(true)
	if next("key")["down"] != false || next("mb")["dn"] != false {
		t.Fatal("held controls were not released")
	}
	if next("stream.prefs")["remote_cursor"] != true {
		t.Fatal("view-only must request the remote cursor")
	}
	s.SendKey(0x41, true)
	s.SendMouseWheel(120)
	s.SendGamepadState(0, 1, 0, 0, 0, 0, 0, 0)
	if s.SendClipboard("test") {
		t.Fatal("clipboard was sent in view-only mode")
	}
	for _, command := range []string{"display.extend", "display.mode", "display.remove"} {
		if s.sendControlPacket(map[string]any{"type": command}) {
			t.Fatalf("display mutation %s was sent in view-only mode", command)
		}
	}
	if !s.SelectDisplay(42) {
		t.Fatal("display switching was blocked")
	}
	next("display.select")
	s.SetViewOnly(false)
	if next("stream.prefs")["remote_cursor"] != false {
		t.Fatal("previous cursor preference was not restored")
	}
	s.SendKey(0x41, true)
	next("key")
}
