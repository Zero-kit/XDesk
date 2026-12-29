package retry

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestStartupRetryDistinguishesAuthorizationAndUnavailableServer(t *testing.T) {
	var calls int
	err := Startup(context.Background(), "test", func(context.Context) error {
		calls++
		if calls == 1 {
			return &HTTPError{Status: http.StatusServiceUnavailable}
		}
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("retry result: %d calls, %v", calls, err)
	}

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		permanent := &HTTPError{Status: status}
		calls = 0
		err := Startup(context.Background(), "test", func(context.Context) error {
			calls++
			return permanent
		})
		if !errors.Is(err, permanent) || calls != 1 {
			t.Fatalf("authentication result: %d calls, %v", calls, err)
		}
	}
}

func TestStartupBackoffCanBeCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan struct{})
	done := make(chan error, 1)
	var calls atomic.Int32
	go func() {
		done <- Startup(ctx, "test", func(context.Context) error {
			if calls.Add(1) == 1 {
				close(first)
			}
			return &HTTPError{Status: http.StatusServiceUnavailable}
		})
	}()
	<-first
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || calls.Load() != 1 {
			t.Fatalf("canceled startup: %v after %d calls", err, calls.Load())
		}
	case <-time.After(time.Second):
		t.Fatal("startup did not leave backoff")
	}
}

func TestStartupCancellationDuringNetworkRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := Startup(ctx, "dial", func(context.Context) error {
		cancel()
		return &net.OpError{Op: "dial", Err: ctx.Err()}
	})
	if err != context.Canceled {
		t.Fatalf("got %v, want the context cancellation", err)
	}
}

func TestCanceledWaitWinsExpiredTimer(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 100 {
		if Wait(ctx, 0) {
			t.Fatal("expired retry resumed after cancellation")
		}
	}
}
