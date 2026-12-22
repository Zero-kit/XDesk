package viewer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
)

func TestProtocolMismatchEndsViewerSession(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(signalingMsg{Type: "ws.ready", ProtocolVersion: stream.ProtocolVersion + 1})
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	session := NewSession(Config{ServerURL: server.URL, Token: "test", DeviceID: "host"}, Callbacks{})
	if err := session.Start(ctx); !errors.Is(err, stream.ErrProtocolMismatch) {
		t.Fatalf("expected terminal protocol mismatch, got %v", err)
	}
}

func TestRelayPresentationAndInput(t *testing.T) {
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
		if c.WriteJSON(signalingMsg{Type: "ws.ready"}) != nil {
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
		select {
		case m := <-request:
			if m.Type != "relay.request" || m.To != "host" || m.SessionID != r.URL.Query().Get("session_id") {
				t.Error("invalid relay request")
				return
			}
		case <-time.After(3 * time.Second):
			return
		}
		if c.WriteMessage(websocket.BinaryMessage, []byte{1, 1, 0, 0, 0, 0, 0, 0, 1, 0x65}) != nil {
			return
		}
		for {
			_, data, err := c.ReadMessage()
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
	sess := NewSession(Config{ServerURL: srv.URL, Token: "test", DeviceID: "host", TransportMode: "ws-relay", WaitForPresentation: true}, Callbacks{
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
	sess := NewSession(Config{ServerURL: srv.URL}, Callbacks{OnStatus: func(s string) {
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
