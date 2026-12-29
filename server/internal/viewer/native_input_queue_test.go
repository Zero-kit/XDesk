package viewer

import (
	"context"
	"testing"
	"time"
)

func TestNativeInputQueuePreservesKeysAndPointerOrder(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := newNativeInputQueue(3)
	events := make(chan string, 3)
	q.enqueue(0x5b, true)
	q.enqueueEvent(nativeInputEvent{pointer: func(func() bool) { events <- "click" }})
	q.enqueue(0x5b, false)
	go q.run(ctx, func(_ uint16, down bool, _ func() bool) {
		if down {
			events <- "down"
		} else {
			events <- "up"
		}
	}, func() { events <- "reset" })
	for _, want := range []string{"down", "click", "up"} {
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("input worker stalled")
		}
	}
}

func TestNativeInputQueueInvalidatesOverflowAndResets(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := newNativeInputQueue(2)
	if !q.enqueue(1, true) || !q.enqueue(1, true) || q.enqueue(1, false) {
		t.Fatal("overflow did not return control to the hook")
	}
	<-q.events // Make room while leaving a stale event for the worker to reject.
	if !q.enqueue(2, true) {
		t.Fatal("queue did not accept new generation")
	}
	events := make(chan uint16, 2)
	go q.run(ctx, func(vk uint16, _ bool, _ func() bool) { events <- vk }, func() { events <- 0 })
	for _, want := range []uint16{0, 2} {
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %d, want %d", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("input worker stalled")
		}
	}
}
