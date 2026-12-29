package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestReleaseCacheSharesChannelAndCancelsWaiters(t *testing.T) {
	var cache releaseCache
	var calls atomic.Int32
	ready := make(chan struct{})
	started := make(chan struct{}, 3)
	fetch := func(ctx context.Context, channel string) (releaseCatalog, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return releaseCatalog{}, ctx.Err()
		case <-ready:
			return releaseCatalog{Schema: 1, Releases: []catalogRelease{{Tag: channel}}}, nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := cache.get(ctx, "stable", fetch)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("fetch not started")
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	if _, err := cache.get(stopped, "stable", fetch); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: %v", err)
	}
	close(ready)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, channel := range []string{"stable", "preview", "preview", "stable"} {
		result, err := cache.get(ctx, channel, fetch)
		if err != nil || len(result.Releases) != 1 || result.Releases[0].Tag != channel {
			t.Fatalf("invalid channel result, %v", err)
		}
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("expected one catalog request per channel, got %d", n)
	}
}

func TestBrowserReleaseCatalog(t *testing.T) {
	app, srv := setupTestServer(t)
	status, login := doJSON(t, "POST", srv.URL+"/api/auth/register", "", map[string]string{
		"setup_token": testSetupToken, "username": "checker", "password": "catalog-test-password",
	})
	if status != 200 {
		t.Fatalf("setup returned %d", status)
	}
	token := login["token"].(string)
	const path = "/api/releases/"
	request := func(channel, auth string, want int) map[string]any {
		t.Helper()
		code, data := doJSON(t, "GET", srv.URL+path+channel, auth, nil)
		if code != want {
			t.Fatalf("%s: status %d, want %d", channel, code, want)
		}
		return data
	}
	request("stable", "", 401)
	request("nightly", token, 400)
	for _, channel := range []string{"stable", "preview"} {
		_, err := app.releases.get(t.Context(), channel, func(context.Context, string) (releaseCatalog, error) {
			return releaseCatalog{Schema: 1, Releases: []catalogRelease{
				{Tag: "v4.1.0", Notes: "release notes", PublishedAt: "2026-01-01", Assets: []catalogAsset{{Name: "demo", Size: 10}}},
				{Tag: "v4.2.0-dev.1", Preview: true},
				{Tag: "v4.2.0-dev.2"},
				{Tag: "v4.3.0", Draft: true},
				{Tag: "v4"},
			}}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		data := request(channel, token, 200)
		items := data["releases"].([]any)
		want := 1
		if channel == "preview" {
			want = 3
		}
		if data["schema"] != float64(1) || len(items) != want || items[0].(map[string]any)["notes"] != "release notes" {
			t.Fatalf("wrong catalog for %s: %v", channel, data)
		}
	}
}
