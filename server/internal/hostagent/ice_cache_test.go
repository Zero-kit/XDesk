package hostagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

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
	c.ensureFresh(ctx, srv.URL, "test")
	c.ensureFresh(ctx, srv.URL, "test")
	got := c.snapshot()
	if calls.Load() != 1 || len(got) != 2 || got[0].URLs[0] != "stun:one" || len(got[1].URLs) != 2 || got[1].URLs[1] != "turn:three" || got[1].Username != "u" || got[1].Credential != "p" {
		t.Fatalf("bad ICE snapshot: %#v", got)
	}
	got[0].URLs = nil
	c.fetched = time.Now().Add(-time.Minute)
	c.ensureFresh(ctx, srv.URL, "test")
	if calls.Load() != 1 {
		t.Fatalf("expected cache hit within refresh threshold, got %d calls", calls.Load())
	}
	// Stale cache triggers background refresh without blocking or replacing valid servers.
	c.fetched = time.Now().Add(-(iceCacheTTL + time.Minute))
	c.ensureFresh(ctx, srv.URL, "test")
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	for c.refreshing.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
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
