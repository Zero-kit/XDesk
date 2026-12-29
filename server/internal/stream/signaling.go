package stream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// SignalingHTTPError retains the response status without exposing HTTP headers
// or a response body to session callbacks.
type SignalingHTTPError struct {
	StatusCode int
	cause      error
}

func (e *SignalingHTTPError) Error() string { return fmt.Sprintf("HTTP %d: %v", e.StatusCode, e.cause) }
func (e *SignalingHTTPError) Unwrap() error { return e.cause }

// DialSignaling returns a connection only after both peers have completed the
// signaling handshake. No heartbeat, offer or application command may precede ws.ready.
func DialSignaling(ctx context.Context, endpoint, token string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	header := http.Header{"Authorization": {"Bearer " + token}}
	conn, response, err := WSDialerForURL(endpoint).DialContext(ctx, endpoint, header)
	if err != nil {
		if response == nil {
			return nil, err
		}
		defer response.Body.Close()
		return nil, &SignalingHTTPError{StatusCode: response.StatusCode, cause: err}
	}

	// A proxy can complete the upgrade without forwarding the greeting.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	conn.SetReadLimit(4096)
	kind, raw, err := conn.ReadMessage()
	if !stop() || err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	var ready struct {
		Type string `json:"type"`
		To   string `json:"to"`
	}
	if kind != websocket.TextMessage || json.Unmarshal(raw, &ready) != nil || ready.Type != "ws.ready" || strings.TrimSpace(ready.To) == "" {
		_ = conn.Close()
		return nil, ErrProtocolMismatch
	}
	conn.SetReadLimit(0)
	return conn, nil
}

// RelayTool returns the tool scope shared by the hub and desktop host.
// A plain relay request opens a desktop. Port forwarding has separate signaling.
func RelayTool(payload json.RawMessage) (tool string, valid bool) {
	var request struct {
		Mode string `json:"mode"`
	}
	if len(payload) > 0 && json.Unmarshal(payload, &request) != nil {
		return "", false
	}
	switch mode := strings.ToLower(strings.TrimSpace(request.Mode)); mode {
	case "", "desktop":
		return "", true
	case "workspace", "terminal", "files":
		return mode, true
	default:
		return "", false
	}
}
