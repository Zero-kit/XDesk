package stream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSignalingRequiresValidGreeting(t *testing.T) {
	for _, tc := range []struct {
		name     string
		greeting map[string]any
		valid    bool
	}{
		{"missing identity", map[string]any{"type": "ws.ready"}, false},
		{"empty identity", map[string]any{"type": "ws.ready", "to": ""}, false},
		{"blank identity", map[string]any{"type": "ws.ready", "to": "  "}, false},
		{"wrong identity type", map[string]any{"type": "ws.ready", "to": 5}, false},
		{"offer before greeting", map[string]any{"type": "rtc.offer", "to": "peer"}, false},
		{"valid", map[string]any{"type": "ws.ready", "to": "peer"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upgrader := websocket.Upgrader{}
				ws, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer ws.Close()
				_ = ws.WriteJSON(tc.greeting)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			conn, err := DialSignaling(ctx, ControllerSignalURL(server.URL), "test")
			if conn != nil {
				defer conn.Close()
			}
			if tc.valid {
				if err != nil || conn == nil {
					t.Fatalf("valid greeting refused: %v", err)
				}
			} else if conn != nil || !errors.Is(err, ErrProtocolMismatch) {
				t.Fatalf("wanted terminal protocol mismatch, got %v", err)
			}
		})
	}
}

func TestSignalingRetryAfter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	_, err := DialSignaling(t.Context(), "ws"+server.URL[4:], "test")
	var response *SignalingHTTPError
	if !errors.As(err, &response) || response.StatusCode != 429 || response.RetryAfter != 7*time.Second {
		t.Fatalf("lost overload hint: %v", err)
	}
}
