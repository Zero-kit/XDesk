package qstream

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
func (*recoveryStream) Close() error                     { return nil }
func (s *recoveryStream) Write(p []byte) (int, error) {
	if s.fail {
		return 0, os.ErrDeadlineExceeded
	}
	return len(p), nil
}

func TestVideoWriteBudget(t *testing.T) {
	const ms = time.Millisecond
	for _, tc := range []struct {
		name          string
		period, write time.Duration
		slow, healthy bool
	}{
		{"120Hz overrun", time.Second / 120, 9 * ms, true, false},
		{"144Hz overrun", time.Second / 144, 7 * ms, true, false},
		{"120Hz no headroom", time.Second / 120, 8 * ms, false, false},
		{"120Hz fast", time.Second / 120, 3 * ms, false, true},
		{"60Hz overrun", time.Second / 60, 18 * ms, true, false},
		{"60Hz within budget", time.Second / 60, 15 * ms, false, false},
		{"30Hz within budget", time.Second / 30, 25 * ms, false, false},
		{"30Hz overrun", time.Second / 30, 36 * ms, true, false},
		{"30Hz recovery still capped", time.Second / 30, 12 * ms, false, false},
		{"unspecified", 0, 9 * ms, false, true},
		{"invalid short", ms, 19 * ms, false, false},
		{"invalid long", 2 * time.Second, 21 * ms, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := HostConn{onCongestion: func(bool) {}, onHealthy: func() {}}
			start := time.Unix(100, 0)
			for i := range 3 {
				slow, healthy := h.videoFeedbackLocked(false, tc.period, start, start.Add(tc.write))
				if (slow != nil) != (tc.slow && i == 2) || (healthy != nil) != (tc.healthy && i == 0) {
					t.Fatalf("write %d: slow=%t healthy=%t", i+1, slow != nil, healthy != nil)
				}
				start = start.Add(tc.write)
			}
		})
	}
}

func TestVideoWriteFeedbackHysteresis(t *testing.T) {
	const period = time.Second / 120
	h := HostConn{onCongestion: func(bool) {}, onHealthy: func() {}}
	at := time.Unix(100, 0)
	write := func(key bool, elapsed time.Duration, wantSlow, wantHealthy bool) {
		t.Helper()
		slow, healthy := h.videoFeedbackLocked(key, period, at, at.Add(elapsed))
		if (slow != nil) != wantSlow || (healthy != nil) != wantHealthy {
			t.Fatalf("at %v: slow=%t healthy=%t", at, slow != nil, healthy != nil)
		}
		at = at.Add(elapsed)
	}
	overrun := func() { write(false, 12*time.Millisecond, false, false) }
	for range 4 {
		overrun()
		at = at.Add(time.Second)
	}
	overrun()
	overrun()
	write(true, 80*time.Millisecond, false, false)
	overrun()
	overrun()
	write(false, 6*time.Millisecond, false, false)
	overrun()
	overrun()
	write(false, 12*time.Millisecond, true, false)
	for range 4 {
		overrun()
	}
	at = h.lastEarlyCongest.Add(1500 * time.Millisecond)
	overrun()
	overrun()
	write(false, 12*time.Millisecond, true, false)
	at = h.lastEarlyCongest.Add(2900 * time.Millisecond)
	write(false, time.Millisecond, false, false)
	at = h.lastEarlyCongest.Add(3 * time.Second)
	write(false, time.Millisecond, false, true)
	write(false, time.Millisecond, false, false)
	at = h.lastHealthyTick.Add(3 * time.Second)
	write(false, time.Millisecond, false, true)
}

func TestRecoveryRetryAfterSuppressedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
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
			if err := h.WriteTrackedVideo([]byte{1}, CodecH264, key, time.Second/120, &first); err != nil {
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
	})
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

func TestVideoWriteGradientCongestion(t *testing.T) {
	const period = time.Second / 60 // ~16.67ms budget
	h := HostConn{onCongestion: func(bool) {}, onHealthy: func() {}}
	at := time.Unix(200, 0)

	// Oscillating overruns (22ms, 8ms, 24ms, 8ms, ...) never hit slowWriteStreak == 3,
	// yet should trigger early congestion once >= 8 samples span >= 250ms.
	triggered := 0
	for i := range 20 {
		d := 8 * time.Millisecond
		if i%2 == 0 {
			d = 22 * time.Millisecond
		}
		slow, _ := h.videoFeedbackLocked(false, period, at, at.Add(d))
		if slow != nil {
			triggered++
		}
		at = at.Add(max(period, d))
	}
	if triggered == 0 {
		t.Fatal("oscillating overruns failed to trigger gradient congestion")
	}

	// Steady fast writes must stay healthy and never trigger congestion.
	healthy := HostConn{onCongestion: func(bool) {}, onHealthy: func() {}}
	at = time.Unix(300, 0)
	healthyTicks := 0
	for range 30 {
		slow, ok := healthy.videoFeedbackLocked(false, period, at, at.Add(3*time.Millisecond))
		if slow != nil {
			t.Fatal("steady fast writes falsely triggered congestion")
		}
		if ok != nil {
			healthyTicks++
		}
		at = at.Add(period)
	}
	if healthyTicks == 0 {
		t.Fatal("expected at least one healthy callback for steady fast writes")
	}
}

func TestVideoWriteLatencyRecorded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	h := &HostConn{ctx: ctx, cancel: cancel, conn: &recoveryConn{}}
	defer h.Close()

	for i := range 5 {
		if err := h.WriteTrackedVideo([]byte{1, 2, 3}, CodecH264, i == 0, time.Second/60, nil); err != nil {
			t.Fatal(err)
		}
	}
	lat := h.WriteLatency()
	if lat.Count != 5 {
		t.Fatalf("write latency count = %d, want 5", lat.Count)
	}
}
