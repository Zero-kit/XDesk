package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/portforward"
	"xdesk/server/internal/stream"
)

func TestPortForwardAcrossTransports(t *testing.T) {
	for _, mode := range []string{"quic.offer", "rtc.offer", "relay.request"} {
		t.Run(mode, func(t *testing.T) {
			srv := newTestServer(t)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/ice" {
					// Both peers run locally, so the test needs only host ICE candidates.
					writeJSON(w, http.StatusOK, map[string]any{"ice_servers": []any{}})
					return
				}
				srv.ServeHTTP(w, r)
			}))
			t.Cleanup(ts.Close)
			ctx, cancel := context.WithTimeout(context.Background(), 28*time.Second)
			defer cancel()
			code, registered := doJSON(t, "POST", ts.URL+"/api/auth/register", "", map[string]string{
				"username": "forwarder", "password": "password123",
			})
			if code != http.StatusOK {
				t.Fatalf("register: %d %v", code, registered)
			}
			token := registered["token"].(string)
			user := registered["user"].(map[string]any)["id"].(string)
			device := "port-forward-device"
			code, _ = doJSON(t, "POST", ts.URL+"/api/devices/register", token, map[string]string{"id": device, "name": device, "os": "linux"})
			if code != http.StatusOK {
				t.Fatalf("register device: %d", code)
			}
			signaling, _, err := websocket.DefaultDialer.DialContext(ctx, stream.HostSignalURL(ts.URL, device), http.Header{"Authorization": {"Bearer " + token}})
			if err != nil {
				t.Fatal(err)
			}
			defer signaling.Close()
			var ready portforward.Signal
			if err := signaling.ReadJSON(&ready); err != nil || ready.Type != "ws.ready" {
				t.Fatalf("host greeting: %v %v", ready, err)
			}
			policy, _ := portforward.Compile(portforward.Settings{Enabled: true})
			host := portforward.NewHost(policy)
			hostDone := make(chan struct{})
			defer func() {
				cancel()
				_ = signaling.Close()
				<-hostDone
			}()
			var incoming = make(chan portforward.Signal, 16)
			hostControl := portforward.NewHostSignaling(host, ts.URL, token, func(msg portforward.Signal) {
				select {
				case incoming <- msg:
				case <-ctx.Done():
				}
			}, func() []webrtc.ICEServer { return nil })
			go func() {
				defer close(hostDone)
				for {
					var msg portforward.Signal
					if signaling.ReadJSON(&msg) != nil {
						return
					}
					if strings.HasSuffix(msg.Type, ".offer") || msg.Type == "relay.request" {
						if msg.Type != mode {
							incoming <- portforward.Signal{Type: "port_forward.error", Purpose: portforward.Purpose,
								To: msg.From, SessionID: msg.SessionID, ProtocolVersion: portforward.ProtocolVersion, Error: portforward.ErrConnect.Error()}
							continue
						}
					}
					hostControl.Handle(ctx, msg)
				}
			}()
			go func() {
				for {
					select {
					case msg := <-incoming:
						if signaling.WriteJSON(msg) != nil {
							return
						}
					case <-ctx.Done():
						return
					}
				}
			}()

			target, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			_ = target.SetDeadline(time.Now().Add(20 * time.Second))
			served := make(chan error, 1)
			go func() {
				c, err := target.AcceptTCP()
				if err == nil {
					defer c.Close()
					_ = c.SetDeadline(time.Now().Add(8 * time.Second))
					var payload []byte
					payload, err = io.ReadAll(c)
					if err == nil {
						_, err = c.Write(payload)
					}
				}
				served <- err
			}()

			port, err := portforward.RandomPort()
			if err != nil {
				t.Fatal(err)
			}
			rule := portforward.Rule{ID: "rule", Device: device, TargetHost: "127.0.0.1", LocalPort: port, ListenAllIPv4: mode == "relay.request",
				TargetPort: uint16(target.Addr().(*net.TCPAddr).Port)}
			controller := portforward.NewController([]portforward.Rule{rule}, portforward.NewDialer(ts.URL, token), func([]portforward.Rule) error { return nil })
			defer controller.Close("test_end")
			if err := controller.Enable(ctx, rule.ID); err != nil {
				t.Fatal(err)
			}
			local, err := net.DialTimeout("tcp4", rule.LocalAddress(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer local.Close()
			_ = local.SetDeadline(time.Now().Add(8 * time.Second))
			request := bytes.Repeat([]byte("forward payload"), 30000)
			if _, err := local.Write(request); err != nil {
				t.Fatal(err)
			}
			if err := local.(*net.TCPConn).CloseWrite(); err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(local)
			if err != nil || !bytes.Equal(data, request) {
				t.Fatalf("round trip: %d bytes, %v", len(data), err)
			}
			if err := <-served; err != nil {
				t.Fatal(err)
			}

			if mode == "quic.offer" {
				var expected []string
				for _, reason := range []string{"manual", "deleted", "logout", "client_exit"} {
					switch reason {
					case "manual":
						if err := controller.Disable(rule.ID); err != nil {
							t.Fatal(err)
						}
					case "deleted":
						if err := controller.Delete(rule.ID); err != nil {
							t.Fatal(err)
						}
						if err := controller.Save(rule); err != nil {
							t.Fatal(err)
						}
					default:
						controller.Close(reason)
					}
					expected = append(expected, reason)
					logs, err := srv.store.ListAuditLogs(user, 30)
					if err != nil {
						t.Fatal(err)
					}
					var actual []string
					for _, log := range logs {
						if log.Action != "port_forward.disable" {
							continue
						}
						var detail struct {
							Reason string `json:"reason"`
						}
						if err := json.Unmarshal([]byte(log.Detail), &detail); err != nil {
							t.Fatal(err)
						}
						actual = append(actual, detail.Reason)
					}
					want := slices.Clone(expected)
					slices.Reverse(want)
					if !slices.Equal(actual, want) {
						t.Fatalf("disable audit: want %v, got %v", want, actual)
					}
					if err := controller.Enable(ctx, rule.ID); err != nil {
						t.Fatalf("re-enable after %s: %v", reason, err)
					}
				}
			}

			host.Apply(policy, false)
			deadline := time.Now().Add(4 * time.Second)
			for controller.Status()[0].Listening && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if controller.Status()[0].Listening {
				t.Fatal("listener survived host revocation")
			}
			logs, err := srv.store.ListAuditLogs(user, 20)
			if err != nil {
				t.Fatal(err)
			}
			foundEnable := false
			for _, log := range logs {
				if log.Action == "session.connect" || log.Action == "session.disconnect" {
					t.Fatalf("forwarding mutated desktop audit: %v", log)
				}
				foundEnable = foundEnable || log.Action == "port_forward.enable"
			}
			if !foundEnable {
				t.Fatalf("missing forwarding audit: %v", logs)
			}
		})
	}
}
