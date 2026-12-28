package viewer

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/rtp"
	"xdesk/server/internal/stream"
)

func TestAV1RTCCapabilities(t *testing.T) {
	for _, tc := range []struct {
		cfg       Config
		av1, hevc bool
	}{
		{Config{}, false, true},
		{Config{AV1: true}, true, true},
		{Config{Codec: "av1"}, true, true},
		{Config{Codec: "h264", AV1: true}, false, false},
		{Config{Codec: "h264", AV1: true, DeviceOS: "Android 14"}, true, true},
		{Config{Codec: "av1", Chroma444: true}, false, false},
	} {
		s := NewSession(tc.cfg, Callbacks{})
		s.ctx, s.cancel = context.WithCancel(context.Background())
		if err := s.initPeerConnection(s.attempt.Load(), nil); err != nil {
			t.Fatal(err)
		}
		offer, err := s.pc.CreateOffer(nil)
		s.cancel()
		_ = s.pc.Close()
		if err != nil {
			t.Fatal(err)
		}
		sdp := strings.ToUpper(offer.SDP)
		if strings.Contains(sdp, "AV1/90000") != tc.av1 || strings.Contains(sdp, "APT=45\r") != tc.av1 ||
			strings.Contains(sdp, "H265/90000") != tc.hevc || !strings.Contains(sdp, "H264/90000") ||
			strings.Contains(sdp, "VP8/90000") || strings.Contains(sdp, "VP9/90000") {
			t.Fatalf("unexpected offer for codec %q (AV1 %v, 444 %v): %s", tc.cfg.Codec, tc.cfg.AV1, tc.cfg.Chroma444, offer.SDP)
		}
	}
}

func TestAV1RTCReassemblyAndHandover(t *testing.T) {
	data := append([]byte{10, 1, 0, 0x32, 0x80, 0x10}, make([]byte, 2048)...)
	if decoderReady(data[:3], "AV1") || decoderReady(data[3:], "AV1") {
		t.Fatal("incomplete access unit promoted")
	}
	parts := (stream.AV1Payloader{}).Payload(960, data)
	if len(parts) != 4 {
		t.Fatal(len(parts))
	}
	a := newRTPFrameAssembler(false, 0)
	a.isAV1 = true
	now := time.Now()
	var frames [][]byte
	for _, i := range []int{0, 1, 3, 2} {
		out, pli := a.Push(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(i), Timestamp: 1, Marker: i == 3}, Payload: parts[i]}, now)
		if pli {
			t.Fatalf("unexpected PLI at %d", i)
		}
		frames = append(frames, out...)
	}
	if len(frames) != 1 || !decoderReady(frames[0], "AV1") || !bytes.Equal(frames[0], data) {
		t.Fatal("did not recover complete OBU frame")
	}
	for i, payload := range [][]byte{{0x90, 0}, {0x50, 0}} {
		out, pli := a.Push(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(4 + i), Timestamp: uint32(2 + i), Marker: true}, Payload: payload}, now)
		if !pli || len(out) != 0 {
			t.Fatal("fragment delivered to decoder")
		}
	}
}

func TestUnavailableCodecRenegotiatesNextSupportedFormat(t *testing.T) {
	for _, tc := range []struct{ codec, host, want string }{
		{"av1", "Windows", "h265"},
		{"av1", "Linux", "h264"},
		{"hevc", "Windows", "h264"},
	} {
		codec := tc.codec
		s := NewSession(Config{Codec: codec, DeviceOS: tc.host, AV1: true}, Callbacks{})
		s.handleControlText([]byte(`{"type":"host.status","status":"error","error":"` + codec + `_unavailable"}`))
		select {
		case <-s.reconnectCh:
		case <-time.After(time.Second):
			t.Fatal("missing RTC renegotiation")
		}
		if got := s.preferredCodec(); got != tc.want {
			t.Fatalf("%s unavailable on %s, got %s want %s", codec, tc.host, got, tc.want)
		}
	}
}

func TestHDR10ModeAndFrameTransitions(t *testing.T) {
	var active bool
	var changes, frames int
	s := NewSession(Config{AV1: true, HDR10: true, ParallelDirect: true}, Callbacks{
		OnHDR10: func(on bool) { active = on; changes++ },
		OnVideoFrame: func(_ []byte, codec string) {
			if active != (codec == "H.265") {
				t.Fatalf("late HDR10 flag for %s", codec)
			}
			frames++
		},
	})
	for _, mode := range []string{"p2p", "quic", "ws-relay"} {
		for _, codec := range []string{"auto", "h265", "h264", "av1"} {
			prefs := map[string]any{}
			s.addCodecPrefs(prefs, codec, mode)
			on, present := prefs["hdr10"].(bool)
			if on && prefs["codec"] != "h265" {
				t.Fatalf("HDR10 missing explicit HEVC selection: %v", prefs)
			}
			if present != (mode != "p2p") || on != (mode != "p2p" && (codec == "h265" || codec == "auto")) {
				t.Fatalf("%s %s: %v", mode, codec, prefs)
			}
		}
	}
	for _, codec := range []string{"H.265", "H.265", "AV1", "H.264"} {
		s.deliverVideo([]byte{1}, codec, true)
	}
	if changes != 2 || frames != 4 {
		t.Fatalf("changes %d frames %d", changes, frames)
	}
}

func TestHDR10RejectionKeepsHEVCAndSurvivesHandover(t *testing.T) {
	root := NewSession(Config{HDR10: true, ParallelDirect: true}, Callbacks{})
	child := NewSession(Config{HDR10: true}, Callbacks{})
	child.hdr10Rejected = root.hdr10Rejected
	root.handover.active.Store(child)
	conn := stallRelay(t, child)
	root.rejectHDR10(root.attempt.Load())
	if root.hdr10Rejected.Load() {
		t.Fatal("stale decoder disabled the active route's HDR")
	}
	for range 8 {
		root.rejectHDR10(child.attempt.Load())
	}
	awaitRelaySignal(t, conn.started)
	close(conn.resume)
	child.relayWS.stop()
	awaitRelaySignal(t, child.relayWS.done)
	if len(conn.packets) != 1 {
		t.Fatalf("expected a single SDR preference, got %q", conn.packets)
	}
	var fields map[string]any
	if json.Unmarshal(conn.packets[0][1:], &fields) != nil || fields["type"] != "stream.prefs" ||
		fields["codec"] != "h265" || fields["hdr10"] != false || fields["ws_hevc"] != true {
		t.Fatalf("bad SDR request: %s", conn.packets[0])
	}
	q := decoderQueue{frames: make(chan encodedFrame, 2)}
	q.push(root, []byte{0, 0, 1, 0x26, 1}, "H.265", true)
	if len(q.frames) != 0 {
		t.Fatal("retried a Main10 frame after HDR output failed")
	}
	root.handover.active.Store(nil)
	root.resetAttempt()
	for _, mode := range []string{"ws-relay", "quic"} {
		prefs := map[string]any{}
		root.addCodecPrefs(prefs, root.preferredCodec(), mode)
		if prefs["hdr10"] != false || prefs["ws_hevc"] != true || prefs["codec"] != "h265" || root.preferH264.Load() {
			t.Fatalf("%s forgot SDR fallback or rejected HEVC: %v", mode, prefs)
		}
	}
	if NewSession(root.cfg, Callbacks{}).hdr10Rejected.Load() {
		t.Fatal("renderer failure leaked into a new viewer")
	}
}

func TestHDR10MetricsFollowPresentedRoute(t *testing.T) {
	s := NewSession(Config{HDR10: true}, Callbacks{})
	s.gotFirstFrame.Store(true)
	owner := s.attempt.Load()
	s.deliverVideo([]byte{1}, "H.265", true)
	if got := s.presentedCodecLabel("H.265"); got != "H.265" {
		t.Fatalf("claimed a display range before first presentation: %q", got)
	}
	s.presentedWithHDR10(newAttempt(), "H.265", true)
	if got := s.presentedCodecLabel("H.265"); got != "H.265" {
		t.Fatalf("stale presentation altered the active route: %q", got)
	}
	s.presentedWithHDR10(owner, "H.265", true)
	s.deliverVideo([]byte{1}, "H.265", false)
	if got := s.presentedCodecLabel("H.265"); got != "H.265 · HDR10" {
		t.Fatalf("wire state replaced the presented HDR picture: %q", got)
	}
	s.presentedWithHDR10(owner, "H.265", false)
	if s.presentedCodecLabel("H.265") != "H.265 · SDR" || s.presentedCodecLabel("AV1") != "AV1" {
		t.Fatal("bad SDR label on return to 8-bit output")
	}
	s.presentedWithHDR10(owner, "H.264", false)
	if s.presentedCodecLabel("H.265") != "H.265" {
		t.Fatal("AVC presentation was incorrectly attached to the next HEVC frame")
	}
	s.presentedWithHDR10(owner, "H.265", true)
	s.resetAttempt()
	if s.presentedCodecLabel("H.265") != "H.265" {
		t.Fatal("stale display range on reconnect")
	}
}

func TestHDR10FallbackReassertedOnActiveRoute(t *testing.T) {
	for _, resume := range []bool{false, true} {
		name := "promotion"
		if resume {
			name = "warm relay"
		}
		t.Run(name, func(t *testing.T) {
			root := NewSession(Config{HDR10: true, ParallelDirect: true}, Callbacks{})
			child := NewSession(Config{HDR10: true}, Callbacks{})
			child.hdr10Rejected = root.hdr10Rejected
			before, after := root, child
			if resume {
				before, after = child, root
			}
			// A rejection was scheduled on the old connection. The new
			// connection already negotiated HDR when that happened.
			before.hdr10Rejected.Store(true)
			before.attempt.Load().sdrRequest.Store(true)
			if !resume {
				root.handover.active.Store(child)
			}
			conn := stallRelay(t, after)
			q := decoderQueue{frames: make(chan encodedFrame, 3)}
			idr := []byte{0, 0, 1, 0x26, 1}
			for range 20 {
				q.push(root, idr, "H.265", true)
			}
			awaitRelaySignal(t, conn.started)
			q.push(root, idr, "H.265", false)
			if len(q.frames) != 1 || (<-q.frames).hdr10 {
				t.Fatal("the replacement route failed to deliver its first SDR frame")
			}
			close(conn.resume)
			after.relayWS.stop()
			awaitRelaySignal(t, after.relayWS.done)
			if len(conn.packets) != 1 || !bytes.Contains(conn.packets[0], []byte(`"hdr10":false`)) {
				t.Fatalf("expected one SDR request on the active route, got %q", conn.packets)
			}
		})
	}
}

func TestAV1MobileShareUsesDirectFirst(t *testing.T) {
	offer := make(chan string, 1)
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if err := conn.WriteJSON(map[string]any{"type": "ws.ready", "to": "test"}); err != nil {
			return
		}
		var msg signalingMsg
		if conn.ReadJSON(&msg) == nil {
			offer <- msg.Type
		}
	}))
	defer srv.Close()
	s := NewSession(Config{ServerURL: srv.URL, DeviceID: "share", DeviceOS: "Android 14", ParallelDirect: true}, Callbacks{})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.StartAsync(ctx)
	defer s.Close()
	select {
	case got := <-offer:
		if !s.ViewOnly() || got != "quic.offer" {
			t.Fatalf("mobile share sent %q, viewOnly=%t", got, s.ViewOnly())
		}
	case <-ctx.Done():
		t.Fatal("no direct offer")
	}
}

func TestAV1MobileShareUnsupportedStops(t *testing.T) {
	calls := 0
	s := NewSession(Config{DeviceOS: "Android 14"}, Callbacks{
		OnError: func(msg string) {
			calls++
			if !strings.Contains(msg, "H.264") {
				t.Errorf("wrong error %q", msg)
			}
		},
		OnVideoFrame: func([]byte, string) { t.Error("unsupported video sent to renderer") },
	})
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer s.Close()
	for range 2 {
		s.deliverVideo([]byte{1}, "AV1", false)
	}
	select {
	case <-s.ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("unsupported stream still active")
	}
	if calls != 1 {
		t.Fatalf("reported %d errors", calls)
	}
}

func TestAV1HandoverRemembersOnlyActualFallback(t *testing.T) {
	root := NewSession(Config{Codec: "av1", ParallelDirect: true}, Callbacks{})
	probe := NewSession(Config{Codec: "av1"}, Callbacks{})
	probe.preferH264.Store(true)
	root.copyNativePreferences(probe)
	if root.preferredCodec() != "av1" {
		t.Fatal("temporary probe constrained future connections")
	}
	probe.preferH264.Store(false)
	probe.transportMode = "ws-relay"
	probe.PreferH264()
	root.copyNativePreferences(probe)
	if root.preferredCodec() != "h264" {
		t.Fatal("decoder fallback forgotten")
	}
}

func TestAV1ChromaRenegotiatesOnce(t *testing.T) {
	s := NewSession(Config{Codec: "av1"}, Callbacks{})
	s.activeCodec = "AV1"
	s.SetChroma444(true)
	select {
	case <-s.reconnectCh:
	case <-time.After(time.Second):
		t.Fatal("chroma change did not renegotiate")
	}
	if !s.attempt.Load().codecRetry.Load() || s.preferredCodec() != "h264" {
		t.Fatal("RTC did not switch to AVC immediately")
	}
	s.resetAttempt()
	if s.attempt.Load().codecRetry.Load() {
		t.Fatal("new attempt bypasses network backoff")
	}
}

func TestHDR10CursorAndMobileAudioPreferences(t *testing.T) {
	received := make(chan map[string]any, 16)
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var packet map[string]any
			if len(data) > 1 && data[0] == 3 && json.Unmarshal(data[1:], &packet) == nil {
				received <- packet
			}
		}
	}))
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	next := func(kind string) map[string]any {
		t.Helper()
		timeout := time.After(time.Second)
		for {
			select {
			case pkt := <-received:
				if pkt["type"] == kind {
					return pkt
				}
			case <-timeout:
				t.Fatalf("missing %s", kind)
			}
		}
	}
	view := NewSession(Config{HDR10: true}, Callbacks{})
	view.relayWS, view.transportMode = newRelayWriter(conn, &view.inputSent), "ws-relay"
	defer view.closeRelay()
	for _, remote := range []bool{true, false} {
		view.SetRemoteCursor(remote)
		if p := next("stream.prefs"); p["remote_cursor"] != remote || p["hdr10"] == remote || p["hdr10"] == nil {
			t.Fatalf("cursor change: %v", p)
		}
	}
	for _, only := range []bool{true, false} {
		view.SetViewOnly(only)
		if p := next("stream.prefs"); p["remote_cursor"] != only || p["hdr10"] == only || p["hdr10"] == nil {
			t.Fatalf("view-only change: %v", p)
		}
	}
	share := NewSession(Config{DeviceOS: "Android 14", AudioEnabled: false}, Callbacks{})
	share.relayWS, share.transportMode = view.relayWS, "ws-relay"
	share.hidden.Store(true)
	share.sendCurrentPrefs()
	if next("stream.visibility")["hidden"] != true || next("audio.prefs")["audio_enabled"] != false {
		t.Fatal("hidden or mute setting lost on reconnect")
	}
}

// A TURN-only session starts with WebRTC, so there is no relay frame to
// tell the offer which codec to request. Exercise real Pion SDP and the
// fast retry path when the hardware encoder refuses this format.
func TestAutoAV1InitialTURNOfferAndFallback(t *testing.T) {
	offers := make(chan signalingMsg, 3)
	up := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ice", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ice_servers":[]}`))
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if conn.WriteJSON(signalingMsg{Type: "ws.ready", To: "controller"}) != nil {
			return
		}
		var m signalingMsg
		if conn.ReadJSON(&m) == nil {
			offers <- m
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	s := NewSession(Config{
		ServerURL: server.URL, DeviceID: "host", DeviceOS: "windows amd64",
		TransportMode: "turn", Quality: "balanced", FPSCap: 120, AV1: true, AV1MaxFPS: 120,
	}, Callbacks{})
	s.StartAsync(t.Context())
	defer s.Close()
	for _, codec := range []string{"av1", "h265"} {
		select {
		case m := <-offers:
			var offer struct {
				SDP, Codec string
				AutoAV1    bool `json:"auto_av1"`
			}
			if m.Type != "rtc.offer" || json.Unmarshal(m.Payload, &offer) != nil ||
				offer.Codec != codec || offer.AutoAV1 != (codec == "av1") ||
				strings.Contains(offer.SDP, " AV1/90000") != (codec == "av1") ||
				!strings.Contains(offer.SDP, " H265/90000") {
				t.Fatalf("unexpected %s offer, codec=%s auto_av1=%v", m.Type, offer.Codec, offer.AutoAV1)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no immediate RTC offer for %s", codec)
		}
		if codec == "av1" {
			s.handleControlText([]byte(`{"type":"host.status","status":"error","error":"av1_unavailable"}`))
		}
	}
}
