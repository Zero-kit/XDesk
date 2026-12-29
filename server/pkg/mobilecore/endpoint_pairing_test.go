package mobilecore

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
)

type pairedViewer struct {
	shareKeyframes
	attached chan struct{}
}

func (p *pairedViewer) OnViewerCount(n int) {
	if n == 1 {
		select {
		case p.attached <- struct{}{}:
		default:
		}
	}
}

// Run both mobile bindings through an opaque loopback relay. Neither the
// signaling endpoint nor the byte pump has access to the pairing key.
func TestMobilePairedDesktopRelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	offers := make(chan hostEnvelope, 1)
	sockets := make(chan *websocket.Conn, 2)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" && r.URL.Path != "/ws/relay" {
			http.NotFound(w, r)
			return
		}
		if strings.Contains(r.URL.String(), mobilePairingKey) || r.Header.Get("Authorization") == "Bearer "+mobilePairingKey {
			t.Error("pairing key used in WebSocket upgrade")
		}
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		if r.URL.Path == "/ws/relay" {
			select {
			case sockets <- c:
			case <-ctx.Done():
				c.Close()
			}
			return
		}
		defer c.Close()
		c.WriteJSON(map[string]string{"type": "ws.ready", "to": "android"})
		for {
			_, raw, err := c.ReadMessage()
			if err != nil {
				return
			}
			if bytes.Contains(raw, []byte(mobilePairingKey)) {
				t.Error("pairing key exposed in signaling")
				return
			}
			var env hostEnvelope
			if json.Unmarshal(raw, &env) == nil && env.Type == "relay.request" {
				env.From = "android"
				select {
				case offers <- env:
				case <-ctx.Done():
					return
				}
			}
		}
	}))
	defer server.Close()
	listener := &pairedViewer{attached: make(chan struct{}, 1)}
	hostConfig := &ScreenHostConfig{ServerURL: server.URL, DeviceID: "phone"}
	hostConfig.SetEndpointKey(mobilePairingKey)
	host := NewScreenHost(hostConfig, listener)
	cfg := &Config{ServerURL: server.URL, DeviceID: "phone", DeviceOS: "Android", TransportMode: "ws-relay"}
	cfg.SetEndpointKey(mobilePairingKey)
	controller := NewSession(cfg, nil)
	controller.Start()
	defer controller.Close()
	select {
	case offer := <-offers:
		host.startViewerOffer(ctx, offer)
	case <-ctx.Done():
		t.Fatal("missing mobile relay request")
	}
	var peers [2]*websocket.Conn
	for i := range peers {
		select {
		case peers[i] = <-sockets:
			defer peers[i].Close()
		case <-ctx.Done():
			t.Fatal("missing mobile relay socket")
		}
	}
	for i, source := range peers {
		go func() {
			for {
				kind, packet, err := source.ReadMessage()
				if err != nil || peers[1-i].WriteMessage(kind, packet) != nil {
					return
				}
			}
		}()
	}
	select {
	case <-listener.attached:
	case <-ctx.Done():
		t.Fatal("mobile peer proof did not complete")
	}
}

func TestMobileQUICOfferAndAnswer(t *testing.T) {
	host := NewScreenHost(&ScreenHostConfig{endpointKey: mobilePairingKey}, nil)
	signal := connectShareSignaling(t, host)
	raw := json.RawMessage(`{"auth_token":"fixture-token","opus_datagrams":true}`)
	sealed, err := endpointkey.Seal(mobilePairingKey, "mobile", "quic.offer", raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	host.startViewerOffer(ctx, hostEnvelope{Type: "quic.offer", From: "viewer", SessionID: "mobile", Payload: sealed})
	var reply hostEnvelope
	if err := signal.ReadJSON(&reply); err != nil || reply.Type != "quic.answer" {
		t.Fatalf("missing authenticated QUIC answer: %v", err)
	}
	if bytes.Contains(reply.Payload, []byte("fixture-token")) {
		t.Fatal("QUIC token present in signaling")
	}
	decoded, err := endpointkey.Open(mobilePairingKey, "mobile", "quic.answer", reply.Payload)
	if err != nil || !bytes.Contains(decoded, []byte("fixture-token")) {
		t.Fatal("invalid authenticated QUIC answer")
	}
}
