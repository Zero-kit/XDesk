package stream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// SignalingHTTPError retains the response status without exposing HTTP headers
// or a response body to session callbacks.
type SignalingHTTPError struct {
	StatusCode int
	RetryAfter time.Duration
	cause      error
}

func (e *SignalingHTTPError) Error() string { return fmt.Sprintf("HTTP %d: %v", e.StatusCode, e.cause) }
func (e *SignalingHTTPError) Unwrap() error { return e.cause }

// DialSignaling returns a connection only after both peers have completed the
// signaling handshake. No heartbeat, offer or application command may precede ws.ready.
func DialSignaling(ctx context.Context, endpoint, token string) (*websocket.Conn, error) {
	conn, _, err := DialSignalingWithWelcome(ctx, endpoint, token)
	return conn, err
}

type SignalWelcome struct {
	Type           string `json:"type"`
	To             string `json:"to"`
	QUICResume     bool   `json:"quic_resume"`
	ResumedSession string `json:"resumed_session_id"`
}

func DialSignalingWithWelcome(ctx context.Context, endpoint, token string) (*websocket.Conn, SignalWelcome, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	header := http.Header{"Authorization": {"Bearer " + token}}
	conn, response, err := WSDialerForURL(endpoint).DialContext(ctx, endpoint, header)
	if err != nil {
		if response == nil {
			return nil, SignalWelcome{}, err
		}
		defer response.Body.Close()
		return nil, SignalWelcome{}, &SignalingHTTPError{StatusCode: response.StatusCode, RetryAfter: RetryAfter(response), cause: err}
	}

	// A proxy can complete the upgrade without forwarding the greeting.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	conn.SetReadLimit(4096)
	kind, raw, err := conn.ReadMessage()
	if !stop() || err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, SignalWelcome{}, ctx.Err()
		}
		return nil, SignalWelcome{}, err
	}
	var ready SignalWelcome
	if kind != websocket.TextMessage || json.Unmarshal(raw, &ready) != nil || ready.Type != "ws.ready" || strings.TrimSpace(ready.To) == "" {
		_ = conn.Close()
		return nil, SignalWelcome{}, ErrProtocolMismatch
	}
	conn.SetReadLimit(0)
	return conn, ready, nil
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

// RetryAfter accepts both HTTP dates and delta seconds on temporary overload.
// Limit server-directed waits so a bad clock cannot strand an unattended host.
func RetryAfter(resp *http.Response) time.Duration {
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable {
		return 0
	}
	value := strings.TrimSpace(resp.Header.Get("Retry-After"))
	const ceiling = 30 * time.Second
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil {
		return time.Duration(min(seconds, 30)) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return min(ceiling, max(0, time.Until(at)))
	}
	return 0
}
