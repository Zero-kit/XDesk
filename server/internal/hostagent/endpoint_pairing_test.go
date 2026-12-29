package hostagent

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

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/viewer"
)

// Exercise the desktop viewer's real offer and the agent's signaling loop.
// Stop at the authenticated answer: no ICE candidates, capture device or input are
// needed to check that both bindings agree on session, purpose and key.
func TestDesktopPairingAcrossDirectTransports(t *testing.T) {
	for _, tc := range []struct{ mode, kind string }{{"auto", "quic"}, {"turn", "rtc"}} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			sockets := map[string]chan *websocket.Conn{"controller": make(chan *websocket.Conn, 1), "host": make(chan *websocket.Conn, 1)}
			up := websocket.Upgrader{}
			mux := http.NewServeMux()
			mux.HandleFunc("/api/ice", func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"ice_servers":[]}`))
			})
			mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("role") == "host" && r.URL.Query().Get("account_access") != "1" {
					t.Error("missing account access capability")
				}
				socket, err := up.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				if socket.WriteJSON(signalingEnvelope{Type: "ws.ready", To: "viewer"}) != nil {
					_ = socket.Close()
					return
				}
				select {
				case sockets[r.URL.Query().Get("role")] <- socket:
				case <-ctx.Done():
					_ = socket.Close()
				}
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			peer := func(role string) *websocket.Conn {
				t.Helper()
				select {
				case conn := <-sockets[role]:
					t.Cleanup(func() { conn.Close() })
					deadline, _ := ctx.Deadline()
					conn.SetReadDeadline(deadline)
					return conn
				case <-ctx.Done():
					t.Fatalf("missing %s socket", role)
					return nil
				}
			}
			key := endpointkey.Generate()
			a := NewAgent(Config{EndpointKey: key, ServerURL: srv.URL, DeviceID: "host", AccountAccess: true})
			a.captures.Drain(time.Second)
			hostDone := make(chan struct{})
			go func() { defer close(hostDone); _ = a.runWebSocketLoop(ctx) }()
			defer func() { cancel(); <-hostDone }()
			host := peer("host")
			controllerKey := receiveAccountPairing(t, host, key)
			s := viewer.NewSession(viewer.Config{EndpointKey: controllerKey, ServerURL: srv.URL, DeviceID: "host", TransportMode: tc.mode, Codec: "h264"}, viewer.Callbacks{})
			s.StartAsync(ctx)
			defer s.Close()
			ctrl := peer("controller")
			var offer signalingEnvelope
			if err := ctrl.ReadJSON(&offer); err != nil || offer.Type != tc.kind+".offer" || offer.SessionID == "" {
				t.Fatalf("missing %s offer: %v", tc.kind, err)
			}
			if bytes.Contains(offer.Payload, []byte(key)) || bytes.Contains(offer.Payload, []byte("auth_token")) || bytes.Contains(offer.Payload, []byte(`"sdp"`)) {
				t.Fatal("unsealed endpoint offer")
			}
			raw, err := endpointkey.Open(key, offer.SessionID, offer.Type, offer.Payload)
			if err != nil {
				t.Fatal(err)
			}
			// An unsuccessful pairing must not replace a live slot. The valid
			// offer below is an ordering barrier for the same signaling socket.
			existing := a.reservePeer(ctx, signalingEnvelope{Type: offer.Type, From: "existing", SessionID: "prior"})
			defer a.retirePeer(existing)
			wrong, err := endpointkey.Seal(endpointkey.Generate(), offer.SessionID, offer.Type, raw)
			if err != nil {
				t.Fatal(err)
			}
			for _, payload := range []json.RawMessage{raw, wrong} {
				other := offer
				other.From, other.Payload = "existing", payload
				if err := host.WriteJSON(other); err != nil {
					t.Fatal(err)
				}
			}
			offer.From = "viewer"
			if err := host.WriteJSON(offer); err != nil {
				t.Fatal(err)
			}
			defer a.hangup(offer)
			for {
				var answer signalingEnvelope
				if err := host.ReadJSON(&answer); err != nil {
					t.Fatal(err)
				}
				if answer.Type != tc.kind+".answer" {
					continue
				}
				if answer.SessionID != offer.SessionID || answer.To != offer.From || existing.ctx.Err() != nil {
					t.Fatal("unauthenticated offer changed the current peer")
				}
				if _, err := endpointkey.Open(key, offer.SessionID, answer.Type, answer.Payload); err != nil {
					t.Fatal("agent reply was not authenticated for the viewer")
				}
				return
			}
		})
	}
}

func TestAgentRejectsUnpairedWorkspace(t *testing.T) {
	for _, tc := range []struct{ name, key string }{{"missing", ""}, {"different", endpointkey.Generate()}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			up := websocket.Upgrader{}
			sockets := make(chan *websocket.Conn, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := up.Upgrade(w, r, nil)
				if err == nil {
					sockets <- conn
				}
			}))
			defer srv.Close()
			a := NewAgent(Config{EndpointKey: endpointkey.Generate(), ServerURL: srv.URL})
			env := signalingEnvelope{Type: "relay.request", From: "viewer", SessionID: "hl_workspace", Payload: json.RawMessage(`{"mode":"workspace"}`)}
			slot := a.reservePeer(ctx, env)
			done := make(chan struct{})
			go func() { defer close(done); a.connectPeer(slot, env) }()
			select {
			case c := <-sockets:
				_, err := relaywire.Connect(ctx, c, "workspace/"+env.SessionID, false, tc.key)
				c.Close()
				if err == nil || strings.Contains(err.Error(), a.cfg.EndpointKey) {
					t.Fatal("unpaired workspace accepted or logged pairing key")
				}
			case <-ctx.Done():
				t.Fatal("missing workspace socket")
			}
			select {
			case <-done:
				if slot.peer != nil || slot.ctx.Err() == nil {
					t.Fatal("workspace attached before valid proof")
				}
			case <-ctx.Done():
				t.Fatal("unpaired workspace did not retire")
			}
		})
	}
}
