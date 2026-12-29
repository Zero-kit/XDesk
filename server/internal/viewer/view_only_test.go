package viewer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/clipboard"
	"xdesk/server/internal/viewer/relayqueue"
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

	s := NewSession(Config{ClipboardMode: "text_only"}, Callbacks{})
	s.transportMode = "ws-relay"
	s.relayWS = relayqueue.New(conn, &s.inputSent)
	defer s.closeRelay()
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
	expectClipboard := func(want string) {
		t.Helper()
		if got := next("clipboard.prefs")["clipboard_mode"]; got != want {
			t.Fatalf("clipboard policy = %v, want %s", got, want)
		}
	}
	s.handleControlText([]byte(`{"type":"stream.state","os":"windows","can_send_cad":true}`))
	cad := s.NativeShortcuts()[0]
	s.SendNativeShortcut(cad.Combo)
	if got := next("shortcut")["combo"]; got != "Ctrl+Alt+Del" {
		t.Fatalf("wrong remote shortcut %q", got)
	}
	s.handleControlText([]byte(`{"type":"stream.state","os":"windows"}`))
	s.SendNativeShortcut(cad.Combo) // Stale menu item after capability loss.
	s.changeNativeClipboardMode(int(clipboard.Off))
	expectClipboard("off")
	if s.SendClipboard("secret") {
		t.Fatal("disabled clipboard sent data")
	}
	s.changeNativeClipboardMode(int(clipboard.Text))
	expectClipboard("text_only")
	if s.SendClipboardImage([]byte("secret")) {
		t.Fatal("text-only clipboard sent image")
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
	expectClipboard("off")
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
	expectClipboard("text_only")
	s.SendKey(0x41, true)
	next("key")
	s.SendMouseButtonRel(1, true)
	next("mb")
	s.ResetInput()
	if key := next("key"); key["down"] != false || key["vk"] != float64(0x41) {
		t.Fatal("focus loss failed to release a non-modifier key")
	}
	if next("mb")["dn"] != false {
		t.Fatal("focus loss failed to release a mouse button")
	}
	next("input.reset")

	s.SendKey(0x57, true)
	s.SendMouseButtonRel(0, true)
	next("key")
	next("mb")
	s.SetHidden(true)
	if next("key")["down"] != false || next("mb")["dn"] != false || next("stream.visibility")["hidden"] != true {
		t.Fatal("window hiding did not release controls before suspending capture")
	}
	expectClipboard("off")
	s.SetHidden(true)
	s.SendKey(0x41, true)
	s.SendMouseWheel(120)
	s.SendMouseButtonRel(0, true)
	s.SendGamepadState(0, 1, 0, 0, 0, 0, 0, 0)
	s.SetHidden(false)
	if next("stream.visibility")["hidden"] != false {
		t.Fatal("hidden window sent input or a duplicate visibility update")
	}
	expectClipboard("text_only")
	s.SendKey(0x41, true)
	if next("key")["down"] != true {
		t.Fatal("input failed to resume after restoring the window")
	}
}

func TestDelayedFocusReleasePrecedesNewInputAfterRestore(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason uint32
	}{
		{"focus", releaseFocus},
		{"hidden", releaseHidden},
		{"both", releaseFocus | releaseHidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := NewSession(Config{ParallelDirect: true}, Callbacks{})
			active := NewSession(Config{}, Callbacks{})
			root.handover.active.Store(active)
			conn := stallRelay(t, active)
			root.SendKey(0x11, true)
			root.SendMouseButtonRel(0, true)
			root.SendMouseRel(5, -4)
			// The worker is deliberately delayed until after a new event.
			root.markInputRelease(tc.reason)
			root.SendMouseRel(8, -2)
			root.SendKey(0x41, true)
			root.inputPolicyMu.Lock()
			root.flushInputReleaseLocked()
			root.inputPolicyMu.Unlock()
			if len(active.heldKeys) != 1 || active.heldKeys[0x41] != 0x41 || len(active.heldButtons) != 0 {
				t.Fatal("lost new key or retained stale controls")
			}
			if pkt, _ := active.mouse.Take(time.Now()); len(pkt) != 5 || [5]byte(pkt) != stream.EncodeMouseRel(8, -2) {
				t.Fatal("stale or lost post-focus motion")
			}
			close(conn.resume)
			active.relayWS.Stop()
			awaitRelaySignal(t, active.relayWS.Done())
			want := []string{"key", "mb", "key", "mb"}
			if tc.reason&releaseFocus != 0 {
				want = append(want, "input.reset")
			}
			want = append(want, "key")
			if len(conn.packets) != len(want) {
				t.Fatalf("unexpected controls %q", conn.packets)
			}
			for i, typ := range want {
				var m map[string]any
				if json.Unmarshal(conn.packets[i][1:], &m) != nil || m["type"] != typ || (typ == "key" && m["down"] != (i != 2)) || (typ == "mb" && m["dn"] != (i == 1)) {
					t.Fatalf("unexpected event %d: %q", i, conn.packets[i])
				}
			}
		})
	}
}

func TestHiddenStreamSkipsRecoveryAndAdaptiveFeedback(t *testing.T) {
	s := NewSession(Config{ABREnabled: true}, Callbacks{})
	conn := stallRelay(t, s)
	s.gotFirstFrame.Store(true)
	s.hidden.Store(true)
	s.VideoPresented()
	s.evaluateABR(95, 10, time.Now())
	s.RequestKeyframe()
	s.RefreshStream()
	s.requestDecoderKeyframe()
	if !s.pingTransport().IsZero() || s.attempt.Load().watch.presented || s.decoderRefresh.busy.Load() {
		t.Fatal("hidden output counted as a live stream")
	}
	s.hidden.Store(false)
	s.VideoPresented()
	s.RequestKeyframe()
	close(conn.resume)
	s.relayWS.Stop()
	awaitRelaySignal(t, s.relayWS.Done())
	if !s.attempt.Load().watch.presented || len(conn.packets) != 1 || string(conn.packets[0][1:]) != `{"type":"keyframe.req"}` {
		t.Fatalf("unexpected restore packets %q", conn.packets)
	}
}
