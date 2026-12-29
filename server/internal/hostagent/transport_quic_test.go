package hostagent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/stun/v3"
	"github.com/pion/webrtc/v4"

	"xdesk/server/internal/endpointkey"
)

func TestQUICOfferReturnsWithoutWaitingWhenSignalingIsUnavailable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := Agent{cfg: Config{EndpointKey: endpointkey.Generate()}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.handleQUICOffer(&peerSlot{ctx: ctx}, signalingEnvelope{
			Type: "quic.offer", From: "viewer", SessionID: "test",
			Payload: json.RawMessage(`{"auth_token":"fixture"}`),
		})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("QUIC offer waited for a handshake after signaling failed")
	}
}

func TestQUICAnswerDoesNotWaitForICE(t *testing.T) {
	quicAnswerWhileRefreshing(t, nil)
}

func TestQUICAnswerKeepsCachedSTUN(t *testing.T) {
	// Return a synthetic public mapping using only a loopback responder.
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() {
		buf := make([]byte, 1500)
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		request := &stun.Message{Raw: buf[:n]}
		if request.Decode() != nil {
			return
		}
		response := stun.MustBuild(stun.NewTransactionIDSetter(request.TransactionID), stun.BindingSuccess,
			&stun.XORMappedAddress{IP: net.IPv4(192, 0, 2, 1), Port: 4567})
		_, _ = conn.WriteToUDP(response.Raw, from)
	}()
	cached := []webrtc.ICEServer{{URLs: []string{"stun:" + conn.LocalAddr().String()}}}
	if !slices.Contains(quicAnswerWhileRefreshing(t, cached), "192.0.2.1:4567") {
		t.Fatal("missing cached STUN mapping from QUIC answer")
	}
}

// Block the API lookup until the host has sent its QUIC endpoints.
func quicAnswerWhileRefreshing(t *testing.T, cached []webrtc.ICEServer) []string {
	t.Helper()
	var primed atomic.Bool
	lookup := make(chan struct{}, 1)
	release := make(chan struct{})
	sockets := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/ice" {
			if cached != nil && primed.CompareAndSwap(false, true) {
				json.NewEncoder(w).Encode(map[string]any{"ice_servers": cached})
				return
			}
			lookup <- struct{}{}
			<-release
			w.Write([]byte(`{"ice_servers":[]}`))
			return
		}
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		sockets <- conn
	}))
	defer srv.Close()
	defer close(release)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	peer := <-sockets
	defer peer.Close()
	a := NewAgent(Config{ServerURL: srv.URL, EndpointKey: endpointkey.Generate(), DeviceID: "host"})
	a.ws = conn
	if cached != nil {
		// Seed through the real API decoder rather than editing cache internals.
		a.ice.EnsureFresh(t.Context(), srv.URL, "test", false)
		a.ice.RefreshIfDue(t.Context(), srv.URL, "test", true)
	}
	offer := signalingEnvelope{Type: "quic.offer", From: "viewer", SessionID: "test", Payload: []byte(`{"auth_token":"test"}`)}
	slot := a.reservePeer(context.Background(), offer)
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.connectPeer(slot, offer)
	}()
	defer func() { slot.cancel(); <-done }()
	select {
	case <-lookup:
	case <-time.After(2 * time.Second):
		t.Fatal("QUIC offer did not trigger a background ICE lookup")
	}
	_ = peer.SetReadDeadline(time.Now().Add(700 * time.Millisecond))
	var answer signalingEnvelope
	if err := peer.ReadJSON(&answer); err != nil {
		t.Fatalf("missed the viewer's QUIC answer deadline while ICE was pending: %v", err)
	}
	var payload struct{ Endpoints []string }
	plain, err := endpointkey.Open(a.cfg.EndpointKey, offer.SessionID, answer.Type, answer.Payload)
	if err != nil || answer.Type != "quic.answer" || json.Unmarshal(plain, &payload) != nil || len(payload.Endpoints) == 0 {
		t.Fatal("missing QUIC endpoints")
	}
	return payload.Endpoints
}
