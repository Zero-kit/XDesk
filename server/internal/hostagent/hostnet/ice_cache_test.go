package hostnet

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func pendingICE(c *ICECache) <-chan struct{} {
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
	var c ICECache
	c.EnsureFresh(context.Background(), srv.URL, "test", false)
	c.EnsureFresh(context.Background(), srv.URL, "test", false)
	c.Prefetch(srv.URL, "test")
	if pendingICE(&c) != nil || calls.Load() != 1 || len(c.Snapshot()) != 0 {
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
	var c ICECache
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c.StartBackgroundRefresh(ctx, srv.URL, "test")
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("ICE preload never started")
	}
	ready := pendingICE(&c)
	joined := make(chan (<-chan struct{}), 32)
	for range cap(joined) {
		go func() { joined <- c.Prefetch(srv.URL, "test") }()
	}
	for range cap(joined) {
		if got := <-joined; got == nil || got != ready {
			t.Fatal("prefetch failed to join the shared lookup")
		}
	}
	start := time.Now()
	c.EnsureFresh(ctx, srv.URL, "test", true)
	if elapsed := time.Since(start); elapsed > 700*time.Millisecond || calls.Load() != 1 {
		t.Fatalf("cold offer took %s and issued %d ICE lookups including preload", elapsed, calls.Load())
	}

	// The probe timeout must leave a late TURN response available to a
	// foreground offer even when it takes longer than the probe budget.
	time.AfterFunc(iceProbeTimeout+100*time.Millisecond, func() { close(release) })
	c.EnsureFresh(ctx, srv.URL, "test", false)
	if calls.Load() != 1 || len(c.Snapshot()) != 1 {
		t.Fatal("cold offer cancelled or repeated the shared request")
	}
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
	var c ICECache
	c.EnsureFresh(ctx, srv.URL, "test", false)
	c.EnsureFresh(ctx, srv.URL, "test", false)
	got := c.Snapshot()
	if calls.Load() != 1 || len(got) != 2 || got[0].URLs[0] != "stun:one" || len(got[1].URLs) != 2 || got[1].URLs[1] != "turn:three" || got[1].Username != "u" || got[1].Credential != "p" {
		t.Fatalf("bad ICE Snapshot: %#v", got)
	}
	got[0].URLs = nil
	c.fetched = time.Now().Add(-time.Minute)
	c.EnsureFresh(ctx, srv.URL, "test", false)
	if calls.Load() != 1 {
		t.Fatalf("expected cache hit within refresh threshold, got %d calls", calls.Load())
	}
	// Stale cache triggers background refresh without blocking or replacing valid servers.
	c.fetched = time.Now().Add(-(iceCacheRefreshAfter + time.Minute))
	c.EnsureFresh(ctx, srv.URL, "test", false)
	if done := pendingICE(&c); done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("refresh did not complete")
		}
	}
	c.RefreshIfDue(ctx, srv.URL, "test", true)
	if done := pendingICE(&c); done != nil {
		<-done
	}
	if calls.Load() != 3 || len(c.Snapshot()[0].URLs) != 1 {
		t.Fatal("empty or malformed response replaced cached ICE servers")
	}
	srv.Close()
	c.RefreshIfDue(ctx, srv.URL, "test", true)
	if done := pendingICE(&c); done != nil {
		<-done
	}
	if len(c.Snapshot()) != 2 {
		t.Fatal("transport failure replaced cache")
	}
	var cold ICECache
	<-cold.Prefetch(srv.URL, "test")
	if len(cold.Snapshot()) != 0 || !cold.fetched.IsZero() {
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
	c := ICECache{
		fetched: time.Now().Add(-iceCacheTTL),
		servers: []webrtc.ICEServer{{
			URLs: []string{"stun:discovery:3478", "turn:expired:3478"}, Username: "old", Credential: "test",
		}},
	}
	first := c.RefreshIfDue(ctx, srv.URL, "test", false)
	if first == nil || c.Prefetch(srv.URL, "test") != first {
		t.Fatal("expired cache did not expose one shared refresh to WebRTC")
	}
	if got := c.Snapshot(); len(got) != 1 || !slices.Equal(got[0].URLs, []string{"stun:discovery:3478"}) || got[0].Credential != nil || got[0].Username != "" {
		t.Fatal("expired TURN credentials escaped while refreshing STUN")
	}
	time.AfterFunc(25*time.Millisecond, func() { close(release) })
	c.EnsureFresh(ctx, srv.URL, "test", false)
	if got := c.Snapshot(); calls.Load() != 1 || len(got) != 1 || got[0].Username != "fresh" {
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
	c := ICECache{
		fetched: time.Now(),
		servers: []webrtc.ICEServer{
			{URLs: []string{"stun:discovery"}},
			{URLs: []string{"turn:external"}, Username: "static", Credential: "test"},
			{URLs: []string{"turns:embedded"}, Username: strconv.FormatInt(time.Now().Unix(), 10) + ":session:user", Credential: "test"},
		},
	}
	c.EnsureFresh(context.Background(), srv.URL, "test", false)
	if got := c.Snapshot(); calls.Load() != 1 || len(got) != 2 || got[1].Username != "static" {
		t.Fatal("expired temporary credentials survived a failed refresh or erased a valid server")
	}
	c.fetched = time.Now().Add(-iceCacheTTL)
	c.EnsureFresh(context.Background(), srv.URL, "test", false)
	if got := c.Snapshot(); calls.Load() != 2 || len(got) != 1 || got[0].URLs[0] != "stun:discovery" {
		t.Fatal("failed refresh should keep discovery and withhold all stale relays")
	}
}
