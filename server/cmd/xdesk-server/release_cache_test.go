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
