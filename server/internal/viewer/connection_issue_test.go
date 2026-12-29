package viewer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/stream"
)

// Complete a real WebSocket greeting and wait for the session-scoped offer.
func signalTestServer(t *testing.T, reply func(*websocket.Conn, string)) string {
	t.Helper()
	up := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if conn.WriteJSON(signalingMsg{Type: "ws.ready", To: "peer"}) != nil {
			return
		}
		var offer signalingMsg
		if conn.ReadJSON(&offer) == nil && offer.SessionID != "" {
			reply(conn, offer.SessionID)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestViewerSignalRejection(t *testing.T) {
	defer english.Store(English())
	for _, tc := range []struct{ kind, code, zh, en string }{
		{"rtc.error", "host_remote_control_disabled", "本机被控", "Local Host"},
		{"rtc.error", "device_not_found", "刷新", "refresh"},
		{"rtc.error", "forbidden", "登录账号", "account"},
		{"rtc.error", "unauthorized", "重新登录", "sign in again"},
		{"rtc.error", "host.disconnect", "远端用户", "remote user"},
		{"rtc.error", "unknown_private_detail", "同一服务端", "same server"},
		{"host.disconnect", "", "远端用户", "remote user"},
		{"protocol.error", "", "更新", "update"},
	} {
		for _, language := range []string{"zh", "en"} {
			t.Run(tc.kind+"/"+tc.code+"/"+language, func(t *testing.T) {
				SetLanguage(language)
				var attempts atomic.Int32
				server := signalTestServer(t, func(conn *websocket.Conn, id string) {
					attempts.Add(1)
					// Neither a stale session nor another host may end this attempt.
					_ = conn.WriteJSON(signalingMsg{Type: "rtc.error", SessionID: id + "-old", Error: "target_offline"})
					_ = conn.WriteJSON(signalingMsg{Type: "host.disconnect", From: "other", SessionID: id})
					_ = conn.WriteJSON(signalingMsg{Type: tc.kind, Error: tc.code, From: "host", SessionID: id})
				})
				var notifications []string
				s := NewSession(Config{ServerURL: server, DeviceID: "host", EndpointKey: endpointkey.Generate()}, Callbacks{
					OnError: func(msg string) { notifications = append(notifications, msg) },
				})
				defer s.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				err := s.Start(ctx)
				if err == nil || ctx.Err() != nil || attempts.Load() != 1 || s.ctx.Err() == nil || len(s.reconnectCh) != 0 {
					t.Fatalf("expected a single stopped attempt, attempts=%d err=%v", attempts.Load(), err)
				}
				if len(notifications) != 1 || notifications[0] != err.Error() ||
					!strings.Contains(err.Error(), Localized(tc.zh, tc.en)) || strings.Contains(err.Error(), "unknown_private_detail") {
					t.Fatalf("inconsistent or unsafe guidance: notifications=%v err=%v", notifications, err)
				}
				if tc.kind == "protocol.error" && !errors.Is(err, stream.ErrProtocolMismatch) {
					t.Fatalf("protocol mismatch lost its cause: %v", err)
				}
			})
		}
	}
}

func TestViewerSignalFinalStatus(t *testing.T) {
	// The first callback is still being delivered when the session ends.
	var seen []string
	var s Session
	s.status.deliver = func(message string) {
		seen = append(seen, message)
		if message == "connecting" {
			s.publishStatus("stale", time.Minute)
			s.status.finish("sign in again")
			s.publishStatus("late", 0)
		}
	}
	s.publishStatus("connecting", 0)
	s.status.finish("duplicate")
	if len(seen) != 2 || seen[0] != "connecting" || seen[1] != "sign in again" {
		t.Fatalf("incorrect terminal status delivery: %v", seen)
	}
}

func TestViewerSignalHTTP(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{
		{401, "unauthorized"}, {403, "forbidden"}, {426, "upgrade"}, {503, "retry"}, {429, "retry"},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				http.Error(w, "fixture-only-detail", tc.status)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if tc.code == "retry" {
				_, err := stream.DialSignaling(ctx, stream.ControllerSignalURL(server.URL), "fixture")
				if err == nil || dialRejection(err) != nil || !errors.Is(err, websocket.ErrBadHandshake) {
					t.Fatalf("expected a retryable handshake failure, got %v", err)
				}
				return
			}
			var notifications []string
			s := NewSession(Config{ServerURL: server.URL, DeviceID: "host", EndpointKey: endpointkey.Generate()}, Callbacks{
				OnError: func(msg string) { notifications = append(notifications, msg) },
			})
			defer s.Close()
			err := s.Start(ctx)
			var response *stream.SignalingHTTPError
			if ctx.Err() != nil || attempts.Load() != 1 || !errors.As(err, &response) || response.StatusCode != tc.status || !errors.Is(err, websocket.ErrBadHandshake) {
				t.Fatalf("expected one terminal response, attempts=%d error=%v", attempts.Load(), err)
			}
			want := signalRejection(tc.code)
			if tc.code == "upgrade" {
				want = protocolRejection()
			}
			guidance := fmt.Sprintf("%s (HTTP %d)", want.Error(), tc.status)
			if len(notifications) != 1 || notifications[0] != guidance || err.Error() != guidance {
				t.Fatalf("inconsistent guidance: %v %v", notifications, err)
			}
		})
	}
}

func TestViewerSignalRecovery(t *testing.T) {
	for _, failure := range []string{"target_offline", "device_offline", "socket_drop"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			var attempts atomic.Int32
			server := signalTestServer(t, func(conn *websocket.Conn, id string) {
				if attempts.Add(1) == 1 {
					if failure != "socket_drop" {
						_ = conn.WriteJSON(signalingMsg{Type: "rtc.error", SessionID: id, Error: failure})
					}
					return
				}
				_ = conn.WriteJSON(signalingMsg{Type: "host.disconnect", From: "host", SessionID: id})
			})
			var offline atomic.Bool
			s := NewSession(Config{ServerURL: server, DeviceID: "host", EndpointKey: endpointkey.Generate()}, Callbacks{
				OnStatus: func(msg string) {
					if strings.Contains(msg, "XDesk") {
						offline.Store(true)
					}
				},
			})
			defer s.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
			defer cancel()
			err := s.Start(ctx)
			if err == nil || err.Error() != signalRejection("host.disconnect").Error() || attempts.Load() != 2 || offline.Load() != (failure != "socket_drop") {
				t.Fatalf("recovery failed, attempts=%d offline=%v err=%v", attempts.Load(), offline.Load(), err)
			}
		})
	}
}

func TestNativeDirectSignalRejection(t *testing.T) {
	for _, state := range []string{"probe", "promoted", "retired_relay"} {
		t.Run(state, func(t *testing.T) {
			started := make(chan struct{}, 1)
			server := signalTestServer(t, func(conn *websocket.Conn, id string) {
				started <- struct{}{}
				_, _, _ = conn.ReadMessage()
			})
			var notifications []string
			root := NewSession(Config{ParallelDirect: true, ServerURL: server, DeviceID: "host", EndpointKey: endpointkey.Generate()}, Callbacks{
				OnError: func(msg string) { notifications = append(notifications, msg) },
			})
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			root.begin(ctx)
			defer root.Close()
			root.initialRelayTried.Store(true)
			child := NewSession(Config{}, Callbacks{})
			child.begin(root.ctx)
			m := root.handover
			m.trial, m.done = child, make(chan struct{})
			if state != "probe" {
				m.active.Store(child)
				child.promotedDirect.Store(true)
			}
			m.retired = state == "retired_relay"
			result := make(chan error, 1)
			go func() { result <- root.run() }()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("missing root offer")
			}
			if m.retired {
				root.reconnectAttempt(root.attempt.Load(), "")
			}
			reason := signalRejection("forbidden")
			if state == "promoted" {
				// The parent is blocked inside ReadMessage, with no signal
				// of its own. A promoted route must wake it before timeout.
				reason = signalRejection("host.disconnect")
			}
			root.completeNativeDirect(child, reason)
			if state == "probe" {
				if root.ctx.Err() != nil || root.retryViaRelay.Load() {
					t.Fatal("probe ended the current route")
				}
				cancel()
				if err := <-result; err != nil || len(notifications) != 0 {
					t.Fatalf("probe failure leaked to the viewer: %v %v", err, notifications)
				}
				return
			}
			if err := <-result; err != reason || ctx.Err() != nil || len(notifications) != 1 || notifications[0] != reason.Error() ||
				root.retryViaRelay.Load() || len(root.reconnectCh) != 0 {
				t.Fatalf("active refusal did not terminate once: %v %v", err, notifications)
			}
		})
	}
}
