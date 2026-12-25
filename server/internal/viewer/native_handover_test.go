package viewer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/quic-go/quic-go"
	"xdesk/server/internal/qstream"
)

func TestNativeRelayUpgradesToQUICAndResumesAfterDrop(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cert, fingerprint, err := qstream.GeneratePinnedCert()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := quic.ListenAddr("127.0.0.1:0", qstream.ServerTLSConfig(cert), qstream.QUICConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	original := make(chan string, 1)
	host := make(chan *qstream.HostConn, 1)
	promoted := make(chan struct{}, 1)
	standby := make(chan bool, 4)
	frames := make(chan byte, 8)
	upgrader := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if conn.WriteJSON(signalingMsg{Type: "ws.ready", DirectUpgrade: true}) != nil {
			return
		}
		var offer signalingMsg
		if conn.ReadJSON(&offer) != nil {
			return
		}
		switch offer.Type {
		case "relay.request":
			original <- offer.SessionID
		case "quic.offer":
			select {
			case initial := <-original:
				if !offer.Candidate || offer.CandidateFor != initial || offer.SessionID == initial {
					t.Error("direct candidate does not reference the live relay attempt")
					return
				}
			case <-ctx.Done():
				return
			}
			var request struct {
				Token string `json:"auth_token"`
			}
			if json.Unmarshal(offer.Payload, &request) != nil || request.Token == "" {
				t.Error("invalid QUIC authentication request")
				return
			}
			raw, _ := json.Marshal(map[string]any{
				"endpoints": []string{listener.Addr().String()}, "cert_sha256": fingerprint,
				"auth_token": request.Token, "opus_datagrams": true,
			})
			if conn.WriteJSON(signalingMsg{Type: "quic.answer", SessionID: offer.SessionID, Payload: raw}) != nil {
				return
			}
			hc, err := qstream.AcceptHost(ctx, listener, request.Token, func(raw []byte) {
				var packet struct{ Type string }
				if json.Unmarshal(raw, &packet) == nil && packet.Type == "stream.promote" {
					promoted <- struct{}{}
				}
			}, nil, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer hc.Close()
			host <- hc
		default:
			t.Errorf("unexpected offer %s", offer.Type)
			return
		}
		for conn.ReadJSON(&offer) == nil {
		}
	})
	mux.HandleFunc("/ws/relay", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		send := func(data []byte) { _ = conn.WriteMessage(websocket.BinaryMessage, data) }
		send(append([]byte{3}, []byte(`{"type":"transport.capabilities"}`)...))
		send(append([]byte{3}, []byte(`{"type":"displays.list","active_id":1,"displays":[{"id":1,"is_main":true}]}`)...))
		send([]byte{1, 1, 0, 0, 0, 0, 0x21})
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if len(data) < 2 || data[0] != 3 {
				continue
			}
			var packet struct {
				Type    string
				Standby bool
			}
			if json.Unmarshal(data[1:], &packet) == nil && packet.Type == "stream.standby" {
				standby <- packet.Standby
				if !packet.Standby {
					send([]byte{1, 1, 0, 0, 0, 0, 0x23})
				}
			}
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	root := NewSession(Config{ServerURL: server.URL, DeviceID: "test", ParallelDirect: true, WaitForPresentation: true}, Callbacks{
		OnPCM: func([]int16) {},
		OnVideoFrame: func(frame []byte, _ string) {
			frames <- frame[len(frame)-1]
		},
	})
	root.StartAsync(ctx)
	defer root.Close()
	expectFrame := func(lastByte byte) {
		t.Helper()
		select {
		case got := <-frames:
			if got != lastByte {
				t.Fatalf("frame ended with %x, want %x", got, lastByte)
			}
		case <-ctx.Done():
			t.Fatalf("missing frame %x", lastByte)
		}
	}
	expectFrame(0x21)
	root.VideoPresented()
	root.probeNativeDirect(time.Now().Add(4 * time.Second))
	var direct *qstream.HostConn
	select {
	case direct = <-host:
	case <-ctx.Done():
		t.Fatal("QUIC candidate did not connect")
	}
	idr := []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 0x22}
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for root.routed() == root {
		if err := direct.WriteVideoFrame(idr, false); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("candidate did not promote on the complete keyframe")
		}
	}
	expectFrame(0x22)
	select {
	case <-promoted:
	case <-ctx.Done():
		t.Fatal("host did not receive candidate promotion")
	}
	root.VideoPresented()
	direct.Close()
	for _, want := range []bool{true, false} {
		select {
		case got := <-standby:
			if got != want {
				t.Fatalf("relay standby %v, want %v", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("relay never received standby=%v", want)
		}
	}
	expectFrame(0x23)
}

func TestNativeHandoverRetainsRelayUntilPresentation(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	root.ctx, root.cancel = context.WithCancel(context.Background())
	defer root.cancel()
	child := NewSession(Config{WaitForPresentation: true}, Callbacks{})
	child.ctx, child.cancel = context.WithCancel(root.ctx)
	defer child.cancel()
	m := root.handover
	m.trial, m.done = child, make(chan struct{})
	m.active.Store(child)
	m.render = time.NewTimer(time.Hour)
	t.Cleanup(func() {
		if m.render != nil {
			m.render.Stop()
		}
		if m.warm != nil {
			m.warm.Stop()
		}
	})
	if root.routed() != child || m.warm != nil {
		t.Fatal("relay must remain open while waiting for the candidate decoder")
	}
	if !root.confirmNativeDirect(child) || m.render != nil || m.warm == nil {
		t.Fatal("presentation must start the relay warm-standby observation period")
	}
	firstTimer := m.warm
	if !root.confirmNativeDirect(child) || m.warm != firstTimer {
		t.Fatal("additional presentation callbacks restarted the standby window")
	}
	root.completeNativeDirect(child, nil)
	if root.routed() != root || m.warm != nil {
		t.Fatal("candidate closure must restore the relay route")
	}
}

func TestNativeHandoverDefersDuringInputAndFileTransfer(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.connected.Store(true)
	s.gotFirstFrame.Store(true)
	s.mainDisplay.Store(true)
	now := time.Now()
	if !s.nativeHandoverIdle() {
		t.Fatal("idle primary display should be eligible for handover")
	}
	s.lastInputUnixMs.Store(now.UnixMilli())
	if !s.nativeHandoverIdle() {
		t.Fatal("recent pointer movement alone must not prevent handover")
	}
	s.inputGamepads = 1
	if !s.nativeCanProbe() || s.nativeHandoverIdle() {
		t.Fatal("held input permits probing but must defer handover")
	}
	s.inputGamepads = 0
	s.fileSending.Store(1)
	if s.nativeHandoverIdle() {
		t.Fatal("handover would interrupt an active file transfer")
	}
}

func TestStreamPrefsWSHEVC(t *testing.T) {
	upgrader := websocket.Upgrader{}
	got := make(chan map[string]any, 4)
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
			if len(data) < 2 || data[0] != 3 {
				continue
			}
			var pkt map[string]any
			if json.Unmarshal(data[1:], &pkt) == nil && pkt["type"] == "stream.prefs" {
				got <- pkt
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + srv.URL[len("http"):]
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	s := NewSession(Config{Quality: "balanced", FPSCap: 60}, Callbacks{})
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer s.cancel()
	s.connected.Store(true)
	s.transportMode = "ws-relay"
	s.relayWS = conn

	readPrefs := func() map[string]any {
		t.Helper()
		select {
		case p := <-got:
			return p
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for stream.prefs")
			return nil
		}
	}

	s.applyStreamPrefs("balanced", 60, true)
	p := readPrefs()
	if p["ws_hevc"] != true {
		t.Fatalf("expected ws_hevc=true for auto codec without chroma444, got %#v", p["ws_hevc"])
	}

	s.chroma444.Store(true)
	s.applyStreamPrefs("balanced", 60, true)
	p = readPrefs()
	if p["ws_hevc"] != false {
		t.Fatalf("expected ws_hevc=false when chroma444 is enabled, got %#v", p["ws_hevc"])
	}

	s.chroma444.Store(false)
	s.PreferH264()
	p = readPrefs()
	if p["ws_hevc"] != false || p["codec"] != "h264" {
		t.Fatalf("expected ws_hevc=false and codec=h264 after PreferH264, got %#v", p)
	}
}
