package stream

import (
	"sync/atomic"
	"testing"
	"time"
)

type queueFrame struct{ at time.Time }

func (f queueFrame) RelayVideoInfo() ([]byte, time.Time) {
	return []byte{1, 5, 0, 0, 0, 0, 0x0a, 2, 0, 0, 0x32, 2, 0, 0}, f.at
}

func TestRelayVideoSelectionRaceAndIdle(t *testing.T) {
	var q RelayVideoQueue[queueFrame]
	var queued atomic.Int64
	ch := make(chan queueFrame, 2)
	now := time.Unix(1000, 0)
	q.Push(ch, &queued, queueFrame{now}, false)
	old := <-ch
	q.Push(ch, &queued, queueFrame{now.Add(time.Millisecond)}, true)
	if send, req := q.Take(ch, &queued, old, now.Add(time.Second)); send || req != RelayOK {
		t.Fatal("superseded frame affected new key")
	}
	if len(ch) != 1 {
		t.Fatal("key lost")
	}
	if send, req := q.Take(ch, &queued, <-ch, now.Add(time.Second)); !send || req != RelayOK || queued.Load() != 0 {
		t.Fatal("dropped final idle desktop update")
	}
}

func TestRelayVideoRetryThrottled(t *testing.T) {
	var q RelayVideoQueue[queueFrame]
	var queued atomic.Int64
	ch := make(chan queueFrame, 1)
	now := time.Unix(1000, 0)
	q.Push(ch, &queued, queueFrame{now}, false)
	if q.Push(ch, &queued, queueFrame{now}, false) != RelayCongested {
		t.Fatal("initial request missing")
	}
	if q.Push(ch, &queued, queueFrame{now.Add(900 * time.Millisecond)}, false) != RelayOK {
		t.Fatal("request repeated too early")
	}
	if q.Push(ch, &queued, queueFrame{now.Add(time.Second)}, false) != RelayRetry || len(ch) != 0 || queued.Load() != 0 {
		t.Fatal("missing retry or sent a dependent frame")
	}
}

func TestRelayRecoveryDoesNotThrottleNextGapForASecond(t *testing.T) {
	var q RelayVideoQueue[queueFrame]
	var queued atomic.Int64
	ch := make(chan queueFrame, 1)
	now := time.Unix(1000, 0)
	push := func(ms int, key bool) RelayRefresh {
		return q.Push(ch, &queued, queueFrame{now.Add(time.Duration(ms) * time.Millisecond)}, key)
	}
	push(0, false)
	if push(1, false) != RelayCongested {
		t.Fatal("missing initial request")
	}
	push(50, true)
	if send, refresh := q.Take(ch, &queued, <-ch, now.Add(52*time.Millisecond)); !send || refresh != RelayOK {
		t.Fatal("unable to deliver recovery frame")
	}
	push(75, false)
	if push(76, false) != RelayOK {
		t.Fatal("refreshed faster than the encoder accepts requests")
	}
	if push(310, false) != RelayCongested {
		t.Fatal("fresh loss still throttled by the previous gap")
	}
	if push(990, false) != RelayOK || len(ch) != 0 || queued.Load() != 0 {
		t.Fatal("unbounded retries or leaked deltas")
	}
}

func TestOversizedIDRReducesRateWithoutConsumingControlReserve(t *testing.T) {
	var q RelayVideoQueue[queueFrame]
	var queued atomic.Int64
	queued.Store(4096)
	ch := make(chan queueFrame, 2)
	now := time.Unix(1000, 0)
	q.Push(ch, &queued, queueFrame{now}, false)
	skip := func(dt time.Duration, size int, key bool, want RelayRefresh) {
		t.Helper()
		got, refresh := q.Skip(ch, &queued, size, key, now.Add(dt))
		if !got || refresh != want || queued.Load() != 4096 || len(ch) != 0 {
			t.Fatalf("skip=%t refresh=%d bytes=%d", got, refresh, queued.Load())
		}
	}
	skip(0, relayVideoBytes+1, true, RelayCongested)
	skip(20*time.Millisecond, relayVideoBytes+1, true, RelayOK)
	skip(time.Second, 500, false, RelayRetry)
	skip(2*time.Second, relayVideoBytes+1, true, RelayCongested)
	if drop, _ := q.Skip(ch, &queued, 800, true, now.Add(3*time.Second)); drop {
		t.Fatal("recoverable keyframe was rejected")
	}
	q.Push(ch, &queued, queueFrame{now.Add(3 * time.Second)}, true)
	if drop, _ := q.Skip(ch, &queued, 500, false, now.Add(4*time.Second)); drop {
		t.Fatal("delta still rejected after recovery")
	}
}
