package viewer

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/stream"
)

func TestLegacySignalingLeavesNormalFallbackInCharge(t *testing.T) {
	var dials atomic.Int32
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		dials.Add(1)
		if err := conn.WriteJSON(map[string]string{"type": "ws.ready", "to": "legacy-peer"}); err != nil {
			return
		}
		_, _, _ = conn.ReadMessage()
	}))
	defer server.Close()
	endpoint := stream.ControllerSignalURL(server.URL) + "&quic_resume=1"
	conn, welcome, err := stream.DialSignalingWithWelcome(t.Context(), endpoint, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	s := NewSession(Config{}, Callbacks{})
	s.ctx = t.Context()
	s.connected.Store(true)
	s.gotFirstFrame.Store(true)
	s.transportMode = "quic"
	s.ws = conn
	got, rejected := s.resumeQUICSignaling(s.attempt.Load(), endpoint, conn, welcome, io.ErrUnexpectedEOF)
	if got != nil || rejected != nil || s.ws != conn || dials.Load() != 1 {
		t.Fatalf("legacy peer should use the existing recovery path without a resume dial: dial count=%d rejection=%v", dials.Load(), rejected)
	}
}
