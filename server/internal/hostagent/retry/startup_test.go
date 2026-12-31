package retry

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestStartupKeepsRetryingAtCapDuringLongOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		last := start
		calls := 0
		err := Startup(t.Context(), "test", func(context.Context) error {
			now := time.Now()
			if calls > 0 {
				want := 30 * time.Second
				if calls <= 5 {
					want = time.Second << (calls - 1)
				}
				if elapsed := now.Sub(last); elapsed < want*4/5 || elapsed > want {
					t.Fatalf("retry %d waited %v, cap %v", calls, elapsed, want)
				}
			}
			calls++
			last = now
			if now.Sub(start) >= 16*time.Minute {
				return nil
			}
			return &HTTPError{Status: http.StatusServiceUnavailable}
		})
		if err != nil || last.Sub(start) < 16*time.Minute {
			t.Fatalf("startup stopped after %v with %v", last.Sub(start), err)
		}
	})
}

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

func TestStartupRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		count := 0
		err := Startup(t.Context(), "throttled", func(context.Context) error {
			count++
			if count == 1 {
				return &HTTPError{Status: 429, RetryAfter: 7 * time.Second}
			}
			return nil
		})
		if err != nil || time.Since(start) != 7*time.Second || count != 2 {
			t.Fatal(count, time.Since(start), err)
		}
	})
}
