package signaling

import (
	"context"
	"testing"
)

func TestCancelledPreviewRequestRemovesWaiter(t *testing.T) {
	host := &peer{done: make(chan struct{}), sendCh: make(chan []byte, 1)}
	hub := &Hub{
		rooms:    map[string]*userRoom{"user": {hosts: map[string]*peer{"host": host}}},
		previews: make(map[string]*devicePreview),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := hub.GetOrRequestPreview(ctx, "user", "host", true); ok {
		t.Fatal("cancelled preview unexpectedly succeeded")
	}
	if waiters := hub.previews["user:host"].waiters; len(waiters) != 0 {
		t.Fatalf("cancelled request retained %d preview waiters", len(waiters))
	}
}
