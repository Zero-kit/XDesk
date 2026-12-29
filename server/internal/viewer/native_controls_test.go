package viewer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativePrivacyRequiresMatchingHostConfirmation(t *testing.T) {
	var statuses []string
	s := NewSession(Config{}, Callbacks{OnStatus: func(text string) { statuses = append(statuses, text) }})
	s.handleControlText([]byte(`{"type":"privacy.state","enabled":true,"complete":true}`))
	if !s.privacyMode.Load() || len(statuses) != 0 {
		t.Fatal("initial host state should check the menu without toasting")
	}
	var timedOut atomic.Bool
	timer := time.AfterFunc(time.Hour, func() { timedOut.Store(true) })
	defer timer.Stop()
	req := &privacyRequest{id: "ours", on: false, timer: timer}
	s.privacyPending.Store(req)
	for _, msg := range []string{
		`{"type":"privacy.state","id":"other","enabled":true,"complete":true}`,
		`{"type":"privacy.state","id":"ours","enabled":false}`,
		`{"type":"privacy.state","enabled":true,"complete":true}`,
	} {
		s.handleControlText([]byte(msg))
	}
	if s.privacyPending.Load() != req || len(statuses) != 0 {
		t.Fatal("unrelated state completed a pending action")
	}
	s.handleControlText([]byte(`{"type":"privacy.state","id":"ours","enabled":true,"complete":false}`))
	if !s.privacyMode.Load() || s.privacyPending.Load() != nil || len(statuses) != 1 {
		t.Fatal("partial restore must allow retry")
	}
	if req.timer != nil || timedOut.Load() {
		t.Fatal("matching confirmation did not stop its timer")
	}
	s.privacyPending.Store(&privacyRequest{id: "retry", on: false})
	s.handleControlText([]byte(`{"type":"privacy.state","id":"retry","enabled":false,"complete":true}`))
	if s.privacyMode.Load() || len(statuses) != 2 || statuses[1] == statuses[0] {
		t.Fatalf("bad completion: %q", statuses)
	}
	if s.SetPrivacyBlackout(true) || s.privacyPending.Load() != nil || s.privacyMode.Load() {
		t.Fatal("failed send left stale state")
	}
}

func TestTransientStatusCannotClearNewerStatus(t *testing.T) {
	updates := make(chan string, 4)
	s := NewSession(Config{}, Callbacks{OnStatus: func(msg string) { updates <- msg }})
	defer s.Close()
	s.gotFirstFrame.Store(true)
	s.notifyTransientStatus("first", 20*time.Millisecond)
	s.cb.OnStatus("new status")
	if <-updates != "first" || <-updates != "new status" {
		t.Fatal("status updates arrived out of order")
	}
	select {
	case msg := <-updates:
		t.Fatalf("stale timer published %q", msg)
	case <-time.After(60 * time.Millisecond):
	}
}

func TestHiddenAndViewOnlyBlockRemoteInput(t *testing.T) {
	for _, viewOnly := range []bool{false, true} {
		s, host := uploadRelay(t)
		s.hidden.Store(!viewOnly)
		s.viewOnly.Store(viewOnly)
		s.SendMouseButton(0, true, 0.5, 0.5)
		s.SendMouseButtonRel(0, true)
		s.SendShortcut("Win+D")
		if s.SendTypeText("blocked") {
			t.Fatal("text was sent with controls disabled")
		}
		s.SendPowerAction("lock")
		s.sendControlUnchecked(map[string]any{"type": "relay.ping"})
		_, raw, err := host.ReadMessage()
		var msg struct{ Type string }
		if err != nil || len(raw) < 2 || json.Unmarshal(raw[1:], &msg) != nil || msg.Type != "relay.ping" {
			t.Fatalf("viewOnly=%t: unexpected control packet %q (%v)", viewOnly, raw, err)
		}
	}
}

func TestFixedScreenShareCannotEnableControl(t *testing.T) {
	for _, os := range []string{"android", ""} {
		s := NewSession(Config{DeviceOS: os, Chroma444: true, ClipboardMode: "text_image", Quality: "balanced"}, Callbacks{})
		if os == "" {
			s.handleControlText([]byte(`{"type":"stream.state","os":"android","quality":"balanced","fps_cap":30}`))
		}
		s.SetViewOnly(false)
		s.changeNativeStreamPrefs("original", 144)
		s.changeNativeChroma444(true)
		if !s.fixedScreenShare() || !s.ViewOnly() || s.clipboardPreference() != "off" || s.chroma444.Load() || s.quality != "balanced" {
			t.Fatal("fixed encoder or input settings were overridden")
		}
	}
}

func TestNativeShortcutRequiresHostCapability(t *testing.T) {
	var status string
	s := NewSession(Config{}, Callbacks{OnStatus: func(text string) { status = text }})
	s.handleControlText([]byte(`{"type":"stream.state","os":"windows","can_send_cad":true}`))
	if !s.canSendCAD.Load() {
		t.Fatal("host capability not recorded")
	}
	s.handleControlText([]byte(`{"type":"shortcut.notice","message":"unavailable"}`))
	if status != "unavailable" {
		t.Fatal("shortcut error not displayed")
	}
	for _, msg := range []string{
		`{"type":"stream.state","os":"windows"}`,
		`{"type":"stream.state","os":"linux","can_send_cad":true}`,
	} {
		s.handleControlText([]byte(msg))
		if s.canSendCAD.Load() {
			t.Fatal("unsupported shortcut exposed")
		}
	}
}

func TestNativeShortcutMenuFollowsHostAndAccess(t *testing.T) {
	mac := []string{"Cmd+Space", "Cmd+Tab", "Cmd+Option+Esc", "Ctrl+Cmd+Q", "Cmd+Shift+4", "Cmd+H"}
	for _, tc := range []struct {
		os   string
		want []string
	}{
		{"windows", []string{"Ctrl+Shift+Esc", "Win", "Win+D", "Alt+Tab", "PrintScreen"}},
		{"darwin", mac}, {"macos", mac},
		{"linux", []string{"Super", "Super+D", "Alt+Tab", "Ctrl+Alt+T", "PrintScreen"}},
		{"android", nil}, {"", nil},
	} {
		s := NewSession(Config{DeviceOS: tc.os}, Callbacks{})
		var got []string
		for _, item := range s.NativeShortcuts() {
			if item.Title == "" || item.Hint == "" {
				t.Errorf("%s: no action label for %q", tc.os, item.Combo)
			}
			got = append(got, item.Combo)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: shortcuts = %q, want %q", tc.os, got, tc.want)
		}
		s.SetViewOnly(true)
		if len(s.NativeShortcuts()) != 0 {
			t.Errorf("%s: shortcuts exposed in view-only mode", tc.os)
		}
	}
}

func TestNativeClipboardMenuTracksCapabilitiesAndAccess(t *testing.T) {
	images := nativeClipboardImages
	defer func() { nativeClipboardImages = images }()
	s := NewSession(Config{}, Callbacks{})
	nativeClipboardImages = false
	if len(s.nativeClipboardLabels()) != 2 {
		t.Fatal("image sync exposed without local support")
	}
	s.changeNativeClipboardMode(int(clipRich))
	if s.clipboardPreference() != "off" {
		t.Fatal("invalid menu choice enabled clipboard")
	}
	nativeClipboardImages = true
	if len(s.nativeClipboardLabels()) != 3 {
		t.Fatal("missing image sync")
	}
	s.changeNativeClipboardMode(int(clipRich))
	s.changeNativeClipboardMode(-1)
	if s.clipboardPreference() != "text_image" {
		t.Fatal("cancelling the menu lost the rich clipboard choice")
	}
	s.SetViewOnly(true)
	s.changeNativeClipboardMode(int(clipText))
	s.SetViewOnly(false)
	if s.clipboardPreference() != "text_image" {
		t.Fatal("stale menu action changed the view-only session's preference")
	}
}

func TestNativeClipboardPolicyTracksActiveRoute(t *testing.T) {
	relay := NewSession(Config{ParallelDirect: true, ClipboardMode: "text_only"}, Callbacks{})
	child := NewSession(Config{ClipboardMode: "text_image"}, Callbacks{})
	child.candidateFor = "candidate"
	if child.clipboardPreference() != "off" {
		t.Fatal("candidate requested clipboard")
	}
	child.copyNativePreferences(relay)
	relay.handover.active.Store(child)
	child.promotedDirect.Store(true)
	if relay.clipboardPreference() != "off" || child.clipboardPreference() != "text_only" {
		t.Fatal("standby relay retained clipboard")
	}
	relay.changeNativeClipboardMode(int(clipOff))
	relay.copyNativePreferences(child)
	relay.handover.active.Store(nil)
	if relay.clipboardPreference() != "off" {
		t.Fatal("clipboard switch lost on fallback")
	}
	relay.SetClipboardMode("unknown")
	if relay.clipboardPreference() != "off" {
		t.Fatal("unknown mode enabled clipboard")
	}
}

func TestNativePreferenceWritesAreOrderedAndCoalesced(t *testing.T) {
	first := make(chan struct{})
	release := make(chan struct{})
	var unblock sync.Once
	var mu sync.Mutex
	var writes []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Stream map[string]any }
		if r.URL.Path != "/viewer-preferences" || r.Header.Get("X-XDesk-IPC-Token") != "fixture" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("bad preferences request")
		}
		mu.Lock()
		writes = append(writes, body.Stream)
		n := len(writes)
		mu.Unlock()
		if n == 1 {
			close(first)
			<-release
		}
	}))
	defer server.Close()
	defer unblock.Do(func() { close(release) })
	t.Setenv("XDESK_TAURI_IPC", server.URL)
	t.Setenv("XDESK_TAURI_IPC_TOKEN", "fixture")
	s := NewSession(Config{DeviceID: "device"}, Callbacks{})
	s.saveNativePreferences(map[string]any{"quality": "original"})
	select {
	case <-first:
	case <-time.After(2 * time.Second):
		t.Fatal("no preference write")
	}
	s.saveNativePreferences(map[string]any{"quality": "balanced", "fpsCap": 120})
	s.saveNativePreferences(map[string]any{"quality": "eco"})
	unblock.Do(func() { close(release) })
	s.preferenceWrites.drain()
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 2 || writes[0]["quality"] != "original" || writes[1]["quality"] != "eco" || writes[1]["fpsCap"] != float64(120) {
		t.Fatalf("writes: %#v", writes)
	}
}
