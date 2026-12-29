package viewer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/stream"
)

func TestProtocolMismatchEndsViewerSession(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(map[string]any{"type": "ws.ready", "to": ""})
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	session := NewSession(Config{ServerURL: server.URL, Token: "test", DeviceID: "host", EndpointKey: endpointkey.Generate()}, Callbacks{})
	if err := session.Start(ctx); !errors.Is(err, stream.ErrProtocolMismatch) {
		t.Fatalf("expected terminal protocol mismatch, got %v", err)
	}
}

func TestRelayPresentationAndInput(t *testing.T) {
	key := endpointkey.Generate()
	input := make(chan struct{}, 1)
	frame := make(chan struct{}, 1)
	cleared := make(chan struct{}, 2)
	request := make(chan signalingMsg, 1)
	up := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			http.Error(w, "unauthorized", 401)
			return
		}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		if c.WriteJSON(map[string]any{"type": "ws.ready", "to": "peer"}) != nil {
			return
		}
		var m signalingMsg
		if c.ReadJSON(&m) == nil {
			request <- m
		}
		c.ReadMessage()
	})
	mux.HandleFunc("/ws/relay", func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		secure, err := relaywire.Connect(r.Context(), c, "desktop/"+r.URL.Query().Get("session_id"), true, key)
		if err != nil {
			return
		}

		select {
		case m := <-request:
			if m.Type != "relay.request" || m.To != "host" || m.SessionID != r.URL.Query().Get("session_id") {
				t.Error("invalid relay request")
				return
			}
			var initial map[string]any
			if json.Unmarshal(m.Payload, &initial) != nil || initial["type"] != "stream.prefs" ||
				initial["hdr10"] != true || initial["codec"] != "h265" || initial["ws_hevc"] != true ||
				initial["fps_cap"] != float64(60) || initial["bitrate_kbps"] != float64(1500) {
				t.Errorf("missing relay startup preferences: %s", m.Payload)
			}
		case <-time.After(3 * time.Second):
			return
		}
		if secure.WriteMessage(websocket.BinaryMessage, []byte{1, 1, 0, 0, 0, 0, 0, 0, 1, 0x65}) != nil {
			return
		}
		for {
			_, data, err := secure.ReadMessage()
			if err != nil {
				return
			}
			if len(data) > 1 && data[0] == 4 {
				input <- struct{}{}
				return
			}
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected request %s", r.URL.Path) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	sess := NewSession(Config{
		ServerURL: srv.URL, Token: "test", DeviceID: "host", EndpointKey: key, TransportMode: "ws-relay", WaitForPresentation: true,
		HDR10: true, Codec: "auto", FPSCap: 60, Quality: "high", VideoLimitKbps: 1500,
	}, Callbacks{
		OnStatus: func(s string) {
			if s == "" {
				cleared <- struct{}{}
			}
		},
		OnVideoFrame: func(b []byte, codec string) {
			if len(b) == 4 && codec == "H.264" {
				frame <- struct{}{}
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess.StartAsync(ctx)
	defer sess.Close()
	select {
	case <-frame:
	case <-ctx.Done():
		t.Fatal("relay video not delivered")
	}
	select {
	case <-cleared:
		t.Fatal("status cleared before decoder output")
	default:
	}
	sess.VideoPresented()
	select {
	case <-cleared:
	case <-ctx.Done():
		t.Fatal("presentation not acknowledged")
	}
	sess.SendMouseRel(9, 7)
	select {
	case <-input:
	case <-ctx.Done():
		t.Fatal("mouse input not returned")
	}
}

func TestSignalingHandshakeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "unauthorized", 401) }))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var status string
	sess := NewSession(Config{ServerURL: srv.URL, EndpointKey: endpointkey.Generate()}, Callbacks{OnStatus: func(s string) {
		status = s
		if strings.Contains(s, "401") {
			cancel()
		}
	}})
	defer sess.Close()
	sess.Start(ctx)
	if !strings.Contains(status, "401") {
		t.Fatalf("missing HTTP error: %q", status)
	}
}

func TestStreamStateErrorVisibleUntilPresentation(t *testing.T) {
	var status string
	s := NewSession(Config{WaitForPresentation: true}, Callbacks{OnStatus: func(v string) { status = v }, OnStreamState: func(string, int, int, string) {}})
	s.gotFirstFrame.Store(true)
	s.VideoPresented()
	s.handleControlText([]byte(`{"type":"stream.state","error":"capture unavailable"}`))
	s.handleControlText([]byte(`{"type":"stream.state","fps":60}`))
	if !strings.Contains(status, "capture unavailable") {
		t.Fatal(status)
	}
	s.VideoPresented()
	if status != "" {
		t.Fatal(status)
	}
}

func TestViewerRequiresPairingBeforeNetwork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected unpaired request: %s", r.URL.Path)
		http.Error(w, "unpaired", http.StatusUnauthorized)
	}))
	defer srv.Close()
	for _, key := range []string{"", "account.login.token", endpointkey.Generate() + "="} {
		for _, mode := range []string{"auto", "turn", "ws-relay"} {
			var message string
			s := NewSession(Config{
				ServerURL: srv.URL, DeviceID: "host", Token: "account.login.token",
				EndpointKey: key, TransportMode: mode,
			}, Callbacks{OnError: func(text string) { message = text }})
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			err := s.Start(ctx)
			cancel()
			s.Close()
			if !errors.Is(err, endpointkey.ErrPairing) || message == "" || key != "" && strings.Contains(message, key) {
				t.Fatalf("mode %s did not reject invalid pairing with a safe error", mode)
			}
		}
	}
}
