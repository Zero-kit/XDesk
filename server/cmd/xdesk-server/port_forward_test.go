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
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/portforward"
	"xdesk/server/internal/signaling"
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
			code, registered := doJSON(t, "POST", ts.URL+"/api/auth/register", "", map[string]string{"setup_token": testSetupToken,
				"username": "forwarder", "password": "password123-fixture",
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
			hostToken := fixtureHostCredential(t, ts.URL, token, device)
			signaling, _, err := websocket.DefaultDialer.DialContext(ctx, stream.HostSignalURL(ts.URL, device), http.Header{"Authorization": {"Bearer " + hostToken}})
			if err != nil {
				t.Fatal(err)
			}
			defer signaling.Close()
			var ready portforward.Signal
			if err := signaling.ReadJSON(&ready); err != nil || ready.Type != "ws.ready" || ready.To == "" {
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
			hostControl := portforward.NewHostSignaling(host, ts.URL, hostToken, relayTestPairingKey, func(msg portforward.Signal) {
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
					if msg.Type == "account.pair.request" {
						payload, err := endpointkey.SealAccountPairing(relayTestPairingKey, device, msg.Payload)
						if err != nil {
							t.Error(err)
							return
						}
						incoming <- portforward.Signal{Type: "account.pair.response", SessionID: msg.SessionID, Payload: payload}
						continue
					}
					if strings.HasSuffix(msg.Type, ".offer") || msg.Type == "relay.request" {
						if msg.Type != mode {
							incoming <- portforward.Signal{Type: "port_forward.error", Purpose: portforward.Purpose,
								To: msg.From, SessionID: msg.SessionID, Error: portforward.ErrConnect.Error()}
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

			port := sharedForwardTestPort(t)
			rule := portforward.Rule{Protocol: portforward.ProtocolTCP, ID: "rule", Device: device, TargetHost: "127.0.0.1", LocalPort: port, ListenAllIPv4: mode == "relay.request",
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
				verifyRunningForwardTemplateChanges(t, ctx, ts.URL, token, device, target)
			}

			udpRule := verifyUDPForwarding(t, ctx, controller, rule)
			restricted, err := portforward.Compile(portforward.Settings{Enabled: true, Ports: "1"})
			if err != nil {
				t.Fatal(err)
			}
			host.Apply(restricted, true)
			waitForwardStatus(t, controller, udpRule.ID, func(status portforward.RuleStatus) bool {
				return status.Listening && status.Active == 0
			})
			udp, err := net.Dial("udp4", udpRule.LocalAddress())
			if err != nil {
				t.Fatal(err)
			}
			defer udp.Close()
			payload := []byte("UDP policy")
			if _, err := udp.Write(payload); err != nil {
				t.Fatal(err)
			}
			waitForwardStatus(t, controller, udpRule.ID, func(status portforward.RuleStatus) bool {
				return status.Listening && status.Error == portforward.ErrDenied.Error()
			})
			host.Apply(policy, true)
			_ = udp.SetReadDeadline(time.Now().Add(4 * time.Second))
			if _, err := udp.Write(payload); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, 64)
			n, err := udp.Read(buf)
			if err != nil || !bytes.Equal(buf[:n], payload) {
				t.Fatalf("round trip after restoring the policy: %q (%v)", buf[:n], err)
			}
			waitForwardStatus(t, controller, udpRule.ID, func(status portforward.RuleStatus) bool {
				return status.Listening && status.Error == ""
			})

			host.Apply(policy, false)
			deadline := time.Now().Add(4 * time.Second)
			for (controller.Status()[0].Listening || controller.Status()[1].Listening) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if controller.Status()[0].Listening || controller.Status()[1].Listening {
				t.Fatal("listener survived host revocation")
			}
			released, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(udpRule.LocalPort)})
			if err != nil {
				t.Fatalf("UDP port was not released: %v", err)
			}
			released.Close()
			logs, err := srv.store.ListAuditLogs(user, 20)
			if err != nil {
				t.Fatal(err)
			}
			foundEnable := false
			foundUDP := false
			for _, log := range logs {
				if log.Action == "session.connect" || log.Action == "session.disconnect" {
					t.Fatalf("forwarding mutated desktop audit: %v", log)
				}
				foundEnable = foundEnable || log.Action == "port_forward.enable"
				foundUDP = foundUDP || log.Action == "port_forward.enable" && strings.Contains(log.Detail, `"protocol":"udp"`)
			}
			if !foundEnable || !foundUDP {
				t.Fatalf("missing forwarding audit: %v", logs)
			}
		})
	}
}

func sharedForwardTestPort(t *testing.T) uint16 {
	t.Helper()
	// Keep the shared listener outside the ephemeral range used by transport sockets.
	for port := 21000; port < 22000; port++ {
		ip := net.IPv4zero
		udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: port})
		if err != nil {
			continue
		}
		tcp, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip, Port: port})
		_ = udp.Close()
		if err == nil {
			_ = tcp.Close()
			return uint16(port)
		}
	}
	t.Fatal("no port available for both TCP and UDP")
	return 0
}

func verifyUDPForwarding(t *testing.T, ctx context.Context, controller *portforward.Controller, tcp portforward.Rule) portforward.Rule {
	t.Helper()
	target, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = target.Close() })
	if err := target.SetWriteBuffer(1 << 16); err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 1<<16)
		for {
			n, src, err := target.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			_, _ = target.WriteToUDPAddrPort(buf[:n], src)
		}
	}()
	rule := tcp
	rule.ID = "udp-rule"
	rule.Protocol = portforward.ProtocolUDP
	rule.TargetPort = uint16(target.LocalAddr().(*net.UDPAddr).Port)
	if err := controller.Save(rule); err != nil {
		t.Fatal(err)
	}
	if err := controller.Enable(ctx, rule.ID); err != nil {
		t.Fatalf("TCP and UDP should share the local port: %v", err)
	}
	first, err := net.Dial("udp4", rule.LocalAddress())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := first.(*net.UDPConn).SetWriteBuffer(1 << 16); err != nil {
		t.Fatal(err)
	}
	second, err := net.Dial("udp4", rule.LocalAddress())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	_ = first.SetDeadline(time.Now().Add(5 * time.Second))
	_ = second.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := first.Write(make([]byte, 32<<10+1)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		socket net.Conn
		packet []byte
	}{
		{first, []byte("first source")},
		{first, bytes.Repeat([]byte{2}, 32<<10)},
		{second, []byte("second source")},
		{second, []byte{}},
	} {
		if _, err := tc.socket.Write(tc.packet); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 1<<16)
		n, err := tc.socket.Read(buf)
		if err != nil || !bytes.Equal(tc.packet, buf[:n]) {
			t.Fatalf("UDP round trip: want %d bytes, got %d (%v)", len(tc.packet), n, err)
		}
	}
	waitForwardStatus(t, controller, rule.ID, func(status portforward.RuleStatus) bool {
		return status.Active == 2
	})
	return rule
}

func waitForwardStatus(t *testing.T, controller *portforward.Controller, id string, ready func(portforward.RuleStatus) bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		for _, status := range controller.Status() {
			if status.ID == id && ready(status) {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("unexpected status for %s: %+v", id, controller.Status())
}

func verifyRunningForwardTemplateChanges(t *testing.T, ctx context.Context, baseURL, editor, device string, target *net.TCPListener) {
	t.Helper()
	request := func(method, path, token string, fields any) map[string]any {
		t.Helper()
		status, data := doJSON(t, method, baseURL+path, token, fields)
		if status != http.StatusOK {
			t.Fatalf("%s %s: %d %v", method, path, status, data)
		}
		return data
	}
	viewer := request("POST", "/api/auth/login", "", map[string]string{"username": "forwarder", "password": "password123-fixture"})["token"].(string)
	socket, _, err := websocket.DefaultDialer.DialContext(ctx, stream.ControllerSignalURL(baseURL),
		http.Header{"Authorization": {"Bearer " + viewer}})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	_ = socket.SetReadDeadline(time.Now().Add(2 * time.Second))
	var ready signaling.Message
	if err := socket.ReadJSON(&ready); err != nil || ready.Type != "ws.ready" || ready.To == "" {
		t.Fatalf("viewer did not connect to signaling: %v %v", ready, err)
	}
	localPort, err := portforward.RandomPort()
	if err != nil {
		t.Fatal(err)
	}
	const route = "/api/account/port-forward-rules"
	created := request("POST", route, editor, map[string]any{
		"name": "Cloud rule", "device_id": device, "local_port": localPort,
		"target_port": target.Addr().(*net.TCPAddr).Port,
	})
	id := created["id"].(string)
	controller := portforward.NewController(nil, portforward.NewDialer(baseURL, viewer), nil)
	defer controller.Close("test_end")
	apply := func(mutation map[string]any) {
		t.Helper()
		wantRev := int64(mutation["sync_rev"].(float64))
		_ = socket.SetReadDeadline(time.Now().Add(2 * time.Second))
		for {
			var event signaling.Message
			if err := socket.ReadJSON(&event); err != nil {
				t.Fatalf("missing template notification for revision %d: %v", wantRev, err)
			}
			if event.Type == "account.sync" && event.SyncRev == wantRev {
				break
			}
		}
		snapshot := request("GET", "/api/account/sync", viewer, nil)
		encoded, err := json.Marshal(snapshot["port_forward_rules"])
		if err != nil {
			t.Fatal(err)
		}
		var rules []portforward.Rule
		if err := json.Unmarshal(encoded, &rules); err != nil {
			t.Fatal(err)
		}
		for i := range rules {
			if rules[i].TargetHost == "" {
				rules[i].TargetHost = "127.0.0.1"
			}
		}
		if err := controller.ReconcileTemplates(int64(snapshot["sync_rev"].(float64)), rules); err != nil {
			t.Fatal(err)
		}
	}
	connect := func(destination *net.TCPListener) (net.Conn, net.Conn) {
		t.Helper()
		if err := controller.Enable(ctx, id); err != nil {
			t.Fatal(err)
		}
		local, err := net.DialTimeout("tcp4", controller.Status()[0].LocalAddress(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = local.Close() })
		deadline := time.Now().Add(3 * time.Second)
		_ = destination.SetDeadline(deadline)
		remote, err := destination.AcceptTCP()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = remote.Close() })
		_ = local.SetDeadline(deadline)
		_ = remote.SetDeadline(deadline)
		return local, remote
	}
	verifyData := func(from, to net.Conn, payload string) {
		t.Helper()
		if _, err := io.WriteString(from, payload); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(payload))
		if _, err := io.ReadFull(to, got); err != nil || string(got) != payload {
			t.Fatalf("forwarded %q, want %q: %v", got, payload, err)
		}
	}
	verifyClosed := func(connections ...net.Conn) {
		t.Helper()
		for _, connection := range connections {
			_ = connection.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := connection.Read(make([]byte, 1)); err != io.EOF {
				t.Fatalf("old connection did not close: %v", err)
			}
		}
	}
	apply(created)
	if status := controller.Status()[0]; status.Listening || status.ListenAllIPv4 {
		t.Fatalf("unexpected first sync state: %+v", status)
	}
	local, remote := connect(target)
	verifyData(local, remote, "before rename")
	apply(request("PATCH", route+"/"+id, editor, map[string]string{"name": "Renamed"}))
	verifyData(remote, local, "after rename")
	next, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	apply(request("PATCH", route+"/"+id, editor, map[string]int{"target_port": next.Addr().(*net.TCPAddr).Port}))
	verifyClosed(local, remote)
	if status := controller.Status()[0]; status.Listening || status.Error != portforward.ErrTemplateChanged.Error() {
		t.Fatalf("changed destination should require explicit restart: %+v", status)
	}
	local, remote = connect(next)
	verifyData(local, remote, "new destination")
	apply(request("DELETE", route+"/"+id, editor, nil))
	verifyClosed(local, remote)
	if len(controller.Status()) != 0 {
		t.Fatal("deleted template is still present")
	}
}
