package main

import (
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/signaling"
)

// Exercise the production 25s Ping / 65s read deadline with a real server
// and encrypted tool relay. Only the controller's protocol Pongs are lost.
// The long timing comparison is opt-in. CI still checks both application
// messages, end-to-end delivery, and immediate authorization revocation.
func TestToolRelayKeepalive(t *testing.T) {
	long := os.Getenv("XDESK_TEST_TOOL_IDLE") == "1"
	for _, mode := range []string{"keepalive", "signal_silent", "relay_silent"} {
		if !long && mode != "keepalive" {
			continue
		}
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			_, srv := setupTestServer(t)
			id := "hl_" + mode
			r := startRelayFixture(t, srv.URL, srv.URL, websocket.DefaultDialer, id, "terminal/"+id, []byte(`{"mode":"terminal"}`))
			drop := func(string) error { return nil }
			if mode != "relay_silent" {
				r.controllerSignal.SetPingHandler(drop)
			}
			if mode != "signal_silent" {
				r.controller.SetPingHandler(drop)
			}
			until := time.Now().Add(82 * time.Second)
			for _, c := range []*websocket.Conn{r.controllerSignal, r.hostSignal, r.controller.Conn, r.host.Conn} {
				if err := c.SetReadDeadline(until); err != nil {
					t.Fatal(err)
				}
			}
			go func() {
				for {
					if _, _, err := r.hostSignal.ReadMessage(); err != nil {
						return
					}
				}
			}()
			pongs := make(chan struct{}, 8)
			go func() {
				defer close(pongs)
				for {
					var msg signaling.Message
					if err := r.controllerSignal.ReadJSON(&msg); err != nil {
						return
					}
					if msg.Type == "pong" {
						pongs <- struct{}{}
					}
				}
			}()
			const ping = "\x03" + `{"type":"relay.ping","ts":1}`
			const pong = "\x03" + `{"type":"relay.pong","ts":1}`
			go func() {
				for {
					_, b, err := r.host.ReadMessage()
					if err != nil || string(b) != ping || r.host.WriteMessage(websocket.BinaryMessage, []byte(pong)) != nil {
						return
					}
				}
			}()
			// For the silent controls, avoid installing the Go client's own
			// 65s read timeout, which could mask a missing server deadline.
			read := r.controller.ReadMessage
			if mode != "keepalive" {
				read = r.controller.Conn.ReadMessage
			}
			frames := make(chan string, 8)
			go func() {
				defer close(frames)
				for {
					_, b, err := read()
					if err != nil {
						return
					}
					frames <- string(b)
				}
			}()
			start := time.Now()
			if mode != "keepalive" {
				select {
				case _, ok := <-frames:
					if ok || time.Since(start) < 62*time.Second {
						t.Fatal("unexpected early relay end")
					}
					t.Logf("relay closed after %v", time.Since(start))
				case <-time.After(72 * time.Second):
					t.Fatal("idle relay stayed open")
				}
				// A relay-only timeout leaves the signaling socket usable.
				if mode == "relay_silent" {
					if err := r.controllerSignal.WriteJSON(signaling.Message{Type: "ping"}); err != nil {
						t.Fatal(err)
					}
				}
				select {
				case _, open := <-pongs:
					if open != (mode == "relay_silent") {
						t.Fatalf("unexpected signaling state after %s", mode)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("could not confirm signaling state")
				}
				return
			}
			check := func() {
				t.Helper()
				if err := r.controllerSignal.WriteJSON(signaling.Message{Type: "ping"}); err != nil {
					t.Fatal(err)
				}
				if err := r.controller.WriteMessage(websocket.BinaryMessage, []byte(ping)); err != nil {
					t.Fatal(err)
				}
				select {
				case _, ok := <-pongs:
					if !ok {
						t.Fatal("signal ended")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("missing pong")
				}
				select {
				case b := <-frames:
					if b != pong {
						t.Fatalf("unexpected response %q", b)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("missing relay.pong")
				}
			}
			check()
			if long {
				for _, sec := range []int{20, 40, 60, 70} {
					time.Sleep(time.Until(start.Add(time.Duration(sec) * time.Second)))
					check()
				}
			}
			code, _ := doJSON(t, http.MethodPatch, srv.URL+"/api/devices/relay-fixture-host", r.controllerToken, map[string]bool{"allow_remote_control": false})
			if code != http.StatusOK {
				t.Fatal(code)
			}
			select {
			case _, ok := <-frames:
				if ok {
					t.Fatal("unexpected data after revoke")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("relay stayed open after revoke")
			}
		})
	}
}
