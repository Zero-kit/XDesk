package qstream

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

type recoveryConn struct {
	quic.Connection
	fail bool
}

func (c *recoveryConn) OpenUniStream() (quic.SendStream, error) {
	return &recoveryStream{fail: c.fail}, nil
}
func (*recoveryConn) CloseWithError(quic.ApplicationErrorCode, string) error { return nil }

type recoveryStream struct {
	quic.SendStream
	fail bool
}

func (*recoveryStream) SetWriteDeadline(time.Time) error { return nil }
func (*recoveryStream) CancelWrite(quic.StreamErrorCode) {}
func (s *recoveryStream) Write(p []byte) (int, error) {
	if s.fail {
		return 0, os.ErrDeadlineExceeded
	}
	return len(p), nil
}

func TestRecoveryRetryAfterSuppressedRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	conn := &recoveryConn{fail: true}
	h := &HostConn{ctx: ctx, cancel: cancel, conn: conn}
	defer h.Close()
	congestion := make(chan bool, 8)
	retries := make(chan struct{}, 8)
	h.SetOnCongestion(func(need bool) { congestion <- need })
	h.SetKeyframeRetry(func() { retries <- struct{}{} })
	var first atomic.Bool
	write := func(key bool) {
		t.Helper()
		if err := h.WriteTrackedVideo([]byte{1}, CodecH264, key, &first); err != nil {
			t.Fatal(err)
		}
	}
	write(true)
	select {
	case need := <-congestion:
		if !need {
			t.Fatal("missing initial request")
		}
	case <-time.After(time.Second):
		t.Fatal("no congestion callback")
	}
	// Drop the initial request as if rate limited. No capture frames arrive.
	select {
	case <-retries:
	case <-time.After(2 * time.Second):
		t.Fatal("idle stream failed to retry")
	}
	write(false)
	if h.VideoSent() != 0 || h.VideoBytesSent() != 0 {
		t.Fatal("failed keyframe or suppressed delta counted as sent")
	}
	write(true)
	select {
	case need := <-congestion:
		if need {
			t.Fatal("failure restarted request budget")
		}
	case <-time.After(time.Second):
		t.Fatal("second failure was not reported")
	}
	if first.Load() {
		t.Fatal("write timeout or dropped delta confirmed migration")
	}
	conn.fail = false
	write(true)
	if !first.Load() {
		t.Fatal("successful keyframe did not confirm migration")
	}
	if got := h.VideoBytesSent(); got != 1 {
		t.Fatalf("sent %d bytes, want only the one-byte keyframe payload", got)
	}
	h.retryIDR(1)
	s := h.VideoRecovery()
	if s.Waits != 1 || s.Retries != 1 || s.Recovered != 1 || s.Waiting != 0 || s.LastRecovery < 500*time.Millisecond || s.Generated != 3 || s.Sent != 1 || h.VideoSent() != 1 {
		t.Fatalf("%+v", s)
	}
	if len(congestion) != 0 || len(retries) != 0 {
		t.Fatal("unexpected callback after success")
	}
}

func TestRecoveryBoundAndClose(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	h := &HostConn{ctx: ctx, cancel: cancel, conn: &recoveryConn{}}
	defer h.Close()
	requests := make(chan struct{}, 8)
	h.SetKeyframeRetry(func() { requests <- struct{}{} })
	h.streamMu.Lock()
	h.beginWaitLocked(time.Now())
	h.streamMu.Unlock()
	// Drive the same callbacks deterministically, stopping their real timers.
	for i := 0; i < 5; i++ {
		h.streamMu.Lock()
		h.recovery.timer.Stop()
		h.streamMu.Unlock()
		h.retryIDR(1)
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d", len(requests))
	}
	h.streamMu.Lock()
	h.endWaitLocked(time.Now(), true)
	h.beginWaitLocked(time.Now())
	h.streamMu.Unlock()
	h.retryIDR(1)
	h.Close()
	h.retryIDR(2)
	if len(requests) != 3 || h.VideoRecovery().Waiting != 0 {
		t.Fatal("stale or closed retry")
	}
}
