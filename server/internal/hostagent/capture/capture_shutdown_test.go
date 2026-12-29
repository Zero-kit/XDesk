package capture

import (
	"context"
	"testing"
	"time"
)

func TestCaptureShutdown(t *testing.T) {
	var lifetime Lifetime
	for i := 0; i < 4; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		if !lifetime.Begin(done, cancel) {
			t.Fatal("capture rejected")
		}
		go func() { <-ctx.Done(); lifetime.End(done) }()
	}
	if !lifetime.Drain(time.Second) {
		t.Fatal("capture shutdown stalled")
	}
	if lifetime.Begin(make(chan struct{}), func() {}) {
		t.Fatal("capture admitted during shutdown")
	}
}

func TestCaptureShutdownTimeout(t *testing.T) {
	var lifetime Lifetime
	done := make(chan struct{})
	lifetime.Begin(done, func() {})
	if lifetime.Drain(time.Millisecond) {
		t.Fatal("stuck driver reported clean shutdown")
	}
	lifetime.End(done)
}
