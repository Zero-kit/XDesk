package hostagent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/stun/v3"
	"github.com/pion/webrtc/v4"
)

func pendingICE(c *iceCache) <-chan struct{} {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.refreshing
}

func TestICECacheEmptyListIsFresh(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Write([]byte(`{"ice_servers":[]}`))
	}))
	defer srv.Close()
	var c iceCache
	c.ensureFresh(context.Background(), srv.URL, "test", false)
	c.ensureFresh(context.Background(), srv.URL, "test", false)
	c.prefetch(srv.URL, "test")
	if pendingICE(&c) != nil || calls.Load() != 1 || len(c.snapshot()) != 0 {
		t.Fatal("a valid empty ICE list must serve both WebRTC and QUIC until the refresh interval")
	}
}

func TestColdICEJoinsPreloadAndBoundsOfferDelay(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			w.Write([]byte(`{"ice_servers":[{"urls":"turn:example.org:3478","username":"user","credential":"test"}]}`))
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	var c iceCache
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c.startBackgroundRefresh(ctx, srv.URL, "test")
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("ICE preload never started")
	}
	start := time.Now()
	c.ensureFresh(ctx, srv.URL, "test", true)
	if elapsed := time.Since(start); elapsed > 700*time.Millisecond || calls.Load() != 1 {
		t.Fatalf("cold offer took %s and issued %d ICE lookups including preload", elapsed, calls.Load())
	}

	// The probe timeout must leave a late TURN response available to a
	// foreground offer even when it takes longer than the probe budget.
	time.AfterFunc(iceProbeTimeout+100*time.Millisecond, func() { close(release) })
	c.ensureFresh(ctx, srv.URL, "test", false)
	if calls.Load() != 1 || len(c.snapshot()) != 1 {
		t.Fatal("cold offer cancelled or repeated the shared request")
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
	lookup := make(chan struct{}, 1)
	release := make(chan struct{})
	sockets := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/ice" {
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
	a := NewAgent(Config{ServerURL: srv.URL, DeviceID: "host"})
	a.ws = conn
	if cached != nil {
		a.ice.servers = cached
		a.ice.fetched = time.Now().Add(-iceCacheRefreshAfter - time.Minute)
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
	if answer.Type != "quic.answer" || json.Unmarshal(answer.Payload, &payload) != nil || len(payload.Endpoints) == 0 {
		t.Fatal("missing QUIC endpoints")
	}
	return payload.Endpoints
}

func TestICECacheRefresh(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ice" || r.Header.Get("Authorization") != "Bearer test" {
			t.Error("missing ICE path or credentials")
		}
		switch calls.Add(1) {
		case 1:
			w.Write([]byte(`{"ice_servers":[{"urls":"stun:one"},{"urls":["turn:two",7,"turn:three"],"username":"u","credential":"p"},{"urls":null}]}`))
		case 2:
			w.Write([]byte(`{}`))
		default:
			w.Write([]byte("invalid"))
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	var c iceCache
	c.ensureFresh(ctx, srv.URL, "test", false)
	c.ensureFresh(ctx, srv.URL, "test", false)
	got := c.snapshot()
	if calls.Load() != 1 || len(got) != 2 || got[0].URLs[0] != "stun:one" || len(got[1].URLs) != 2 || got[1].URLs[1] != "turn:three" || got[1].Username != "u" || got[1].Credential != "p" {
		t.Fatalf("bad ICE snapshot: %#v", got)
	}
	got[0].URLs = nil
	c.fetched = time.Now().Add(-time.Minute)
	c.ensureFresh(ctx, srv.URL, "test", false)
	if calls.Load() != 1 {
		t.Fatalf("expected cache hit within refresh threshold, got %d calls", calls.Load())
	}
	// Stale cache triggers background refresh without blocking or replacing valid servers.
	c.fetched = time.Now().Add(-(iceCacheRefreshAfter + time.Minute))
	c.ensureFresh(ctx, srv.URL, "test", false)
	if done := pendingICE(&c); done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("refresh did not complete")
		}
	}
	c.refresh(ctx, srv.URL, "test")
	if calls.Load() != 3 || len(c.snapshot()[0].URLs) != 1 {
		t.Fatal("empty or malformed response replaced cached ICE servers")
	}
	srv.Close()
	c.refresh(ctx, srv.URL, "test")
	if len(c.snapshot()) != 2 {
		t.Fatal("transport failure replaced cache")
	}
	var cold iceCache
	cold.refresh(ctx, srv.URL, "test")
	if len(cold.snapshot()) != 0 || !cold.fetched.IsZero() {
		t.Fatal("cold start must not inject any ICE endpoints")
	}
}

func TestICECacheExpiryPreservesOnlyDiscoveryWhileRefreshing(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-release:
			w.Write([]byte(`{"ice_servers":[{"urls":"turn:renewed","username":"fresh","credential":"test"}]}`))
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := iceCache{
		fetched: time.Now().Add(-iceCacheTTL),
		servers: []webrtc.ICEServer{{
			URLs: []string{"stun:discovery:3478", "turn:expired:3478"}, Username: "old", Credential: "test",
		}},
	}
	first := c.refreshIfDue(ctx, srv.URL, "test", false)
	if first == nil || c.prefetch(srv.URL, "test") != first {
		t.Fatal("expired cache did not expose one shared refresh to WebRTC")
	}
	if got := c.snapshot(); len(got) != 1 || !slices.Equal(got[0].URLs, []string{"stun:discovery:3478"}) || got[0].Credential != nil || got[0].Username != "" {
		t.Fatal("expired TURN credentials escaped while refreshing STUN")
	}
	time.AfterFunc(25*time.Millisecond, func() { close(release) })
	c.ensureFresh(ctx, srv.URL, "test", false)
	if got := c.snapshot(); calls.Load() != 1 || len(got) != 1 || got[0].Username != "fresh" {
		t.Fatal("foreground WebRTC did not join the in-flight refresh")
	}
}

func TestICECacheCredentialExpiryPrecedesTTL(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	c := iceCache{
		fetched: time.Now(),
		servers: []webrtc.ICEServer{
			{URLs: []string{"stun:discovery"}},
			{URLs: []string{"turn:external"}, Username: "static", Credential: "test"},
			{URLs: []string{"turns:embedded"}, Username: strconv.FormatInt(time.Now().Unix(), 10) + ":session:user", Credential: "test"},
		},
	}
	c.ensureFresh(context.Background(), srv.URL, "test", false)
	if got := c.snapshot(); calls.Load() != 1 || len(got) != 2 || got[1].Username != "static" {
		t.Fatal("expired temporary credentials survived a failed refresh or erased a valid server")
	}
	c.fetched = time.Now().Add(-iceCacheTTL)
	c.ensureFresh(context.Background(), srv.URL, "test", false)
	if got := c.snapshot(); calls.Load() != 2 || len(got) != 1 || got[0].URLs[0] != "stun:discovery" {
		t.Fatal("failed refresh should keep discovery and withhold all stale relays")
	}
}
