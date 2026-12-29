package hostagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/hostagent/microphone"

	"github.com/gorilla/websocket"

	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/stream"
)

func assistanceOffer() signalingEnvelope {
	return signalingEnvelope{Type: "relay.request", From: "guest", SessionID: "assist_0123456789abcdef"}
}

func TestAssistanceRequiresExclusiveDesktopRelay(t *testing.T) {
	a := NewAgent(Config{})
	for _, alter := range []func(*signalingEnvelope){
		func(e *signalingEnvelope) { e.Type = "rtc.offer" },
		func(e *signalingEnvelope) { e.Type = "quic.offer" },
		func(e *signalingEnvelope) { e.Type = "device.command" },
		func(e *signalingEnvelope) { e.Type = "device.preview.req" },
		func(e *signalingEnvelope) { e.Purpose = "port_forward" },
		func(e *signalingEnvelope) { e.Candidate = true },
		func(e *signalingEnvelope) { e.Payload = json.RawMessage(`{"mode":"terminal"}`) },
		func(e *signalingEnvelope) { e.Payload = json.RawMessage(`{"mode":"desktop","type":"stream.prefs"}`) },
	} {
		req := assistanceOffer()
		alter(&req)
		if slot := a.reservePeer(t.Context(), req); slot != nil {
			t.Fatalf("unexpected reservation %+v", req)
		}
	}
	request := assistanceOffer()
	request.Payload = json.RawMessage(`{"mode":"desktop"}`)
	other := signalingEnvelope{Type: "relay.request", From: "owner", SessionID: "desktop"}
	owner := a.reservePeer(t.Context(), other)
	if a.reservePeer(t.Context(), request) != nil {
		t.Fatal("existing controller could approve a prompt")
	}
	a.retirePeer(owner)
	slot := a.reservePeer(t.Context(), request)
	if slot == nil || a.reservePeer(t.Context(), other) != nil || a.reservePeer(t.Context(), request) != nil {
		t.Fatal("guest did not hold an exclusive slot")
	}
	a.retirePeer(slot)
}

func TestAssistanceRequiresFreshLocalConsent(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	for _, confirm := range []bool{false, true} {
		a := NewAgent(Config{ServerURL: server.URL, ConfirmConnections: confirm})
		for _, cancelSignal := range []bool{false, true} {
			ctx, cancel := context.WithCancel(t.Context())
			req := assistanceOffer()
			slot := a.reservePeer(ctx, req)
			if slot == nil {
				t.Fatal("missing reservation")
			}
			asked := false
			a.connectPeerWithApproval(slot, req, func(prompt context.Context) bool {
				asked = true
				if _, ok := prompt.Deadline(); !ok || a.consentGate.Allow(ctx, func(context.Context) bool { return true }) {
					t.Fatal("missing timeout or overlapping prompt")
				}
				if cancelSignal {
					cancel()
					return true // a late answer cannot revive a dead signal
				}
				return false
			})
			cancel()
			if !asked || slot.peer != nil || slot.assistanceApproved || requests.Load() != 0 || slot.ctx.Err() == nil {
				t.Fatal("unapproved request reached the transport")
			}
		}
	}
}

func TestAssistanceRelayEndsWithSignaling(t *testing.T) {
	sockets := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		sockets <- socket
	}))
	defer srv.Close()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	signal, cancelSignal := context.WithCancel(ctx)
	defer cancelSignal()
	a := NewAgent(Config{EndpointKey: endpointkey.Generate(), ServerURL: srv.URL, AllowTerminal: true, PrivacyScreen: true, LockOnDisconnect: true})
	// Exercise relay handshake, packet dispatch and shutdown without opening
	// a real capture device or a local OS dialog during automated tests.
	a.captures.Drain(time.Second)
	req := assistanceOffer()
	req.SessionID = fmt.Sprintf("assist_%d-0123456789abcdef0123456789abcdef", time.Now().Unix()+300)
	key, err := endpointkey.Assistance(a.cfg.EndpointKey, req.SessionID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	slot := a.reservePeer(signal, req)
	finished := make(chan struct{})
	approved := make(chan struct{})
	go func() {
		defer close(finished)
		a.connectPeerWithApproval(slot, req, func(context.Context) bool {
			close(approved)
			return true
		})
	}()
	var socket *websocket.Conn
	select {
	case socket = <-sockets:
	case <-ctx.Done():
		t.Fatal("no relay after approval")
	}
	defer socket.Close()
	select {
	case <-approved:
	default:
		t.Fatal("dialed before consent")
	}
	secure, err := relaywire.Connect(ctx, socket, "desktop/"+req.SessionID, false, key)
	if err != nil {
		t.Fatal(err)
	}
	deadline, _ := ctx.Deadline()
	socket.SetReadDeadline(deadline)
	for _, msg := range []string{
		`{"type":"stream.prefs","audio_enabled":true,"clipboard_mode":"text_image","bitrate_kbps":8000}`,
		`{"type":"stream.standby","standby":true}`,
		`{"type":"clipboard.files.enable","enabled":true}`,
		`{"type":"relay.ping","ts":5}`,
	} {
		if err := secure.WriteMessage(websocket.BinaryMessage, append([]byte{stream.RelayControl}, msg...)); err != nil {
			t.Fatal(err)
		}
	}
	for {
		_, raw, err := secure.ReadMessage()
		if err != nil || len(raw) < 2 || raw[0] != stream.RelayControl || !assistanceReply(raw[1:], false) {
			t.Fatalf("unexpected assistance output: %v", err)
		}
		var packet struct{ Type string }
		if json.Unmarshal(raw[1:], &packet) == nil && packet.Type == "relay.pong" {
			break
		}
	}
	cancelSignal()
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("live relay outlasted signaling")
	}
	a.peersMu.Lock()
	defer a.peersMu.Unlock()
	ps := slot.peer
	if len(a.peers) != 0 || ps == nil || ps.rootCtx.Err() == nil || ps.standby.Load() || ps.audioTrack != nil || !ps.audioMuted.Load() ||
		ps.clipMode != "" || ps.fileClipboard != nil || ps.targetBitrateKbps != 0 || a.privacyActive.Load() || a.hadPeer || a.lockTimer != nil {
		t.Fatal("guest affected tools or global output, or leaked a live session")
	}
}

func TestAssistanceControlBoundaries(t *testing.T) {
	a := NewAgent(Config{AllowTerminal: true})
	ps := &peerSession{recoveryID: assistanceOffer().SessionID, rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 1)}
	for _, kind := range []string{"key", "mb", "input.reset", "keyframe.req", "relay.ping"} {
		if !a.permits(ps, kind) {
			t.Errorf("denied basic input %q", kind)
		}
	}
	for _, kind := range []string{"fs.list", "fs.get", "file.start", "file.chunk", "file.cancel", "pty.open", "mic.start", "audio.prefs",
		"clipboard.files.enable", "clipboard.prefs", "clipboard.text", "privacy.toggle", "system.power", "display.select", "display.extend",
		"stream.standby", "stream.prefs", "gamepad.reset", "shortcut", "app.start", "input.type", "future.feature"} {
		if a.permits(ps, kind) {
			t.Errorf("allowed guest command %q", kind)
		}
	}
	pad := stream.GamepadState{Buttons: 1}.Encode(1)
	for _, raw := range [][]byte{pad[:], {microphone.Tag, 0, 0, 1}, stream.EncodeFileChunk(stream.FileChunkUpload, "x", 0, []byte("x"))} {
		a.handleControlPacket(ps, raw)
		ps.handleInputPacket(raw)
	}
	if ps.activeGamepads.Load() != 0 || ps.gamepadSeq[0] != 0 {
		t.Fatal("accepted gamepad")
	}
	for _, kind := range []string{"clipboard.text", "privacy.state", "display.list", "stream.metrics", "fs.list.res", "pty.output", "future.status"} {
		msg, _ := json.Marshal(map[string]string{"type": kind})
		if ps.sendControl(t.Context(), msg, false, true) {
			t.Errorf("leaked %q", kind)
		}
	}
	if ps.sendControl(t.Context(), []byte(`{"type":"stream.state"}`), true, false) || len(ps.relayCtrlCh) != 0 {
		t.Fatal("binary control leak")
	}
}
