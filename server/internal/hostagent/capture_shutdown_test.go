package hostagent

import (
	"context"
	"testing"
	"time"
)

func TestCaptureShutdown(t *testing.T) {
	var lifetime captureLifetime
	for i := 0; i < 4; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		if !lifetime.begin(done, cancel) {
			t.Fatal("capture rejected")
		}
		go func() { <-ctx.Done(); lifetime.end(done) }()
	}
	if !lifetime.drain(time.Second) {
		t.Fatal("capture shutdown stalled")
	}
	if lifetime.begin(make(chan struct{}), func() {}) {
		t.Fatal("capture admitted during shutdown")
	}
}

func TestCaptureShutdownTimeout(t *testing.T) {
	var lifetime captureLifetime
	done := make(chan struct{})
	lifetime.begin(done, func() {})
	if lifetime.drain(time.Millisecond) {
		t.Fatal("stuck driver reported clean shutdown")
	}
	lifetime.end(done)
}
