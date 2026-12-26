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

func TestAV1UnavailableLocksReconnectToH264(t *testing.T) {
	for _, codec := range []string{"av1", "hevc"} {
		s := NewSession(Config{Codec: codec, AV1: true}, Callbacks{})
		s.handleControlText([]byte(`{"type":"host.status","status":"error","error":"` + codec + `_unavailable"}`))
		select {
		case <-s.reconnectCh:
		case <-time.After(time.Second):
			t.Fatal("missing RTC renegotiation")
		}
		if got := s.preferredCodec(); got != "h264" {
			t.Fatalf("failed decoder selected again: %s", got)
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
