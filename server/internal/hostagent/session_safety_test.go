package hostagent

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestReliableRelayUsesPeerContextWhenCallerOmitsContext(t *testing.T) {
	root, cancel := context.WithCancel(context.Background())
	defer cancel()
	ps := &peerSession{rootCtx: root, relayCtrlCh: make(chan []byte, 1)}
	ps.relayCtrlCh <- []byte("occupied")
	done := make(chan bool, 1)
	go func() { done <- ps.sendControl(nil, []byte("reliable"), false, true) }()
	select {
	case <-done:
		t.Fatal("reliable packet did not wait for the full queue")
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case sent := <-done:
		if sent {
			t.Fatal("packet sent after the session was canceled")
		}
	case <-time.After(time.Second):
		t.Fatal("session cancellation did not release the writer")
	}
}

func TestStartupRetryDistinguishesAuthorizationAndUnavailableServer(t *testing.T) {
	var calls int
	err := retryHostStartup(context.Background(), "test", func(context.Context) error {
		calls++
		if calls == 1 {
			return &startupHTTPError{status: http.StatusServiceUnavailable}
		}
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("retry result: %d calls, %v", calls, err)
	}

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		permanent := &startupHTTPError{status: status}
		calls = 0
		err := retryHostStartup(context.Background(), "test", func(context.Context) error {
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
		done <- retryHostStartup(ctx, "test", func(context.Context) error {
			if calls.Add(1) == 1 {
				close(first)
			}
			return &startupHTTPError{status: http.StatusServiceUnavailable}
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
	err := retryHostStartup(ctx, "dial", func(context.Context) error {
		cancel()
		return &net.OpError{Op: "dial", Err: ctx.Err()}
	})
	if err != context.Canceled {
		t.Fatalf("got %v, want the context cancellation", err)
	}
}

func TestDisplayMutationLeavesOwnershipLockAvailableAndShutdownCancelsIt(t *testing.T) {
	a := &Agent{}
	owner := &peerSession{rootCtx: context.Background()}
	op := a.beginDisplayMutation(owner)
	if op == nil {
		t.Fatal("could not start display mutation")
	}
	if next := a.beginDisplayMutation(owner); next != nil {
		t.Fatal("concurrent hardware mutation was admitted")
	}
	finish := make(chan struct{})
	go func() {
		<-op.ctx.Done()
		a.extension.finishMutation(op)
		close(finish)
	}()
	shutdown := make(chan struct{})
	go func() {
		newDisplayWatch(a).close()
		close(shutdown)
	}()
	for _, signal := range []<-chan struct{}{finish, shutdown} {
		select {
		case <-signal:
		case <-time.After(time.Second):
			t.Fatal("display shutdown blocked waiting for a mutation")
		}
	}
}
