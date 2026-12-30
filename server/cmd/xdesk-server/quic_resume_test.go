package main

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/stream"
)

func TestQUICSignalingResumePreservesAuthenticatedPeer(t *testing.T) {
	_, server := setupTestServer(t)
	fixture := startDesktopRelay(t, server.URL, server.URL, websocket.DefaultDialer)
	endpoint := stream.ControllerSignalURL(server.URL) + "&quic_resume=1"
	first, ready, resume := startQUICSignaling(t, endpoint, fixture.controllerToken, fixture.hostSignal)
	dial := func(address, token string) (stream.SignalWelcome, error) {
		conn, hello, err := stream.DialSignalingWithWelcome(t.Context(), address, token)
		if conn != nil {
			t.Cleanup(func() { _ = conn.Close() })
		}
		return hello, err
	}
	code, other := doJSON(t, "POST", server.URL+"/api/auth/login", "", map[string]string{"username": "relay-fixture", "password": "test-password-fixture"})
	if code != http.StatusOK {
		t.Fatalf("second login: %d", code)
	}
	if _, err := dial(resume, other["token"].(string)); err == nil {
		t.Fatal("different authenticated login resumed a live peer")
	}
	if _, err := dial(resume+"-wrong", fixture.controllerToken); err == nil {
		t.Fatal("unknown session resumed a live peer")
	}
	if err := first.UnderlyingConn().Close(); err != nil {
		t.Fatal(err)
	}
	got, err := dial(resume, fixture.controllerToken)
	if err != nil || got.To != ready.To || got.ResumedSession != "direct-resume-fixture" {
		t.Fatalf("expected same authenticated peer and media session after socket loss: %v %v", got, err)
	}
}

func startQUICSignaling(t *testing.T, endpoint, token string, host *websocket.Conn) (*websocket.Conn, stream.SignalWelcome, string) {
	t.Helper()
	_ = host.SetReadDeadline(time.Now().Add(7 * time.Second))
	first, ready, err := stream.DialSignalingWithWelcome(t.Context(), endpoint, token)
	if err != nil || !ready.QUICResume {
		t.Fatalf("QUIC resume negotiation: %v %v", ready, err)
	}
	t.Cleanup(func() { _ = first.Close() })
	_ = first.SetReadDeadline(time.Now().Add(7 * time.Second))
	const session = "direct-resume-fixture"
	if err := first.WriteJSON(signaling.Message{Type: "quic.offer", To: "relay-fixture-host", SessionID: session}); err != nil {
		t.Fatal(err)
	}
	for {
		var offer signaling.Message
		if err := host.ReadJSON(&offer); err != nil {
			t.Fatal(err)
		}
		if offer.Type == "quic.offer" && offer.SessionID == session {
			if offer.From != ready.To {
				t.Fatal("server assigned a different controller identity")
			}
			break
		}
	}
	if err := host.WriteJSON(signaling.Message{Type: "quic.answer", To: ready.To, SessionID: session}); err != nil {
		t.Fatal(err)
	}
	for {
		var answer signaling.Message
		if err := first.ReadJSON(&answer); err != nil {
			t.Fatal(err)
		}
		if answer.Type == "quic.answer" && answer.SessionID == session {
			break
		}
	}
	resume := endpoint + "&resume_peer=" + url.QueryEscape(ready.To) + "&resume_session=" + session
	return first, ready, resume
}

func TestQUICResumeStopsOnRevocationAndExpiry(t *testing.T) {
	for _, scenario := range []string{"controller revoked", "host access disabled", "token expired", "recovery window elapsed"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			app, server := setupTestServer(t)
			fixture := startDesktopRelay(t, server.URL, server.URL, websocket.DefaultDialer)
			endpoint := stream.ControllerSignalURL(server.URL) + "&quic_resume=1"
			token := fixture.controllerToken
			claims, err := app.auth.VerifyToken(token)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "token expired" {
				now := time.Now()
				claims.SessionID = "quic-short-login"
				claims.ExpiresAt = now.Add(4 * time.Second).Unix()
				token, err = app.auth.SignToken(claims)
				if err != nil {
					t.Fatal(err)
				}
				err = app.store.CreateSession(store.Session{ID: claims.SessionID, UserID: claims.UserID,
					TokenHash: auth.HashToken(token), CreatedAt: now.Unix(), LastSeenAt: now.Unix()})
				if err != nil {
					t.Fatal(err)
				}
			}

			first, ready, resume := startQUICSignaling(t, endpoint, token, fixture.hostSignal)
			if err := first.UnderlyingConn().Close(); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "controller revoked":
				code, other := doJSON(t, http.MethodPost, server.URL+"/api/auth/login", "", map[string]string{
					"username": "relay-fixture", "password": "test-password-fixture",
				})
				if code != http.StatusOK {
					t.Fatalf("second login: %d", code)
				}
				code, _ = doJSON(t, http.MethodDelete, server.URL+"/api/auth/sessions/"+claims.SessionID, other["token"].(string), nil)
				if code != http.StatusOK {
					t.Fatalf("revoke original login: %d", code)
				}
			case "host access disabled":
				code, _ := doJSON(t, http.MethodPatch, server.URL+"/api/devices/relay-fixture-host", token,
					map[string]bool{"allow_remote_control": false})
				if code != http.StatusOK {
					t.Fatalf("disable Host access: %d", code)
				}
			case "token expired":
				_ = fixture.hostSignal.SetReadDeadline(time.Unix(claims.ExpiresAt, 0).Add(2 * time.Second))
			case "recovery window elapsed":
				_ = fixture.hostSignal.SetReadDeadline(time.Now().Add(13 * time.Second))
			}
			if scenario != "host access disabled" {
				for {
					var message signaling.Message
					if err := fixture.hostSignal.ReadJSON(&message); err != nil {
						t.Fatalf("expected a hangup for the old QUIC peer: %v", err)
					}
					if message.Type == "rtc.hangup" && message.From == ready.To {
						break
					}
				}
			}
			conn, _, err := stream.DialSignalingWithWelcome(t.Context(), resume, token)
			if conn != nil {
				_ = conn.Close()
			}
			if err == nil {
				t.Fatalf("resumed QUIC after %s", scenario)
			}
		})
	}
}
