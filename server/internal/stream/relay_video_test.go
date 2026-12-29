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

func TestRelayVideoStatsDwellAndDrops(t *testing.T) {
	var q RelayVideoQueue[queueFrame]
	var queued atomic.Int64
	ch := make(chan queueFrame, 2)
	now := time.Unix(1000, 0)

	// Record 10 successful deliveries with 5..50ms dwell times (within 65ms queue age).
	for i := 1; i <= 10; i++ {
		q.Push(ch, &queued, queueFrame{now}, false)
		send, refresh := q.Take(ch, &queued, <-ch, now.Add(time.Duration(i*5)*time.Millisecond))
		if !send || refresh != RelayOK {
			t.Fatalf("delivery %d failed", i)
		}
	}
	// Overflow triggers 1 key request and drops existing queued frames + incoming frame.
	q.Push(ch, &queued, queueFrame{now}, false)
	q.Push(ch, &queued, queueFrame{now}, false)
	if q.Push(ch, &queued, queueFrame{now}, false) != RelayCongested {
		t.Fatal("expected congestion on overflow")
	}
	// Skip while waiting for keyframe drops another frame.
	if drop, _ := q.Skip(ch, &queued, 500, false, now.Add(50*time.Millisecond)); !drop {
		t.Fatal("expected skip while waiting for keyframe")
	}

	st := q.Stats()
	if st.Dwell.Count != 10 || st.Dwell.P50Ms != 25 || st.Dwell.P95Ms != 50 {
		t.Fatalf("unexpected dwell stats: %+v", st.Dwell)
	}
	if st.Dropped != 4 {
		t.Fatalf("dropped = %d, want 4", st.Dropped)
	}
	if st.KeyRequests != 1 {
		t.Fatalf("key requests = %d, want 1", st.KeyRequests)
	}
}

type payloadFrame struct {
	data []byte
	at   time.Time
}

func (f payloadFrame) RelayVideoInfo() ([]byte, time.Time) {
	return f.data, f.at
}

func makeRelayFrame(flags byte, payload []byte, at time.Time) payloadFrame {
	buf := make([]byte, RelayVideoHeader+len(payload))
	buf[0] = 1
	buf[1] = flags
	copy(buf[RelayVideoHeader:], payload)
	return payloadFrame{data: buf, at: at}
}

func TestRelayVideoDropsNonRefWithoutBreakingChain(t *testing.T) {
	var q RelayVideoQueue[payloadFrame]
	var queued atomic.Int64
	ch := make(chan payloadFrame, 2)
	now := time.Unix(1000, 0)

	idr := makeRelayFrame(RelayFlagKeyframe, []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 1}, now)
	refDelta := makeRelayFrame(0, []byte{0, 0, 0, 1, 0x41, 0xaa}, now.Add(time.Millisecond))
	nonRefH264 := makeRelayFrame(0, []byte{0, 0, 0, 1, 0x01, 0xbb}, now.Add(2*time.Millisecond))

	if q.Push(ch, &queued, idr, true) != RelayOK {
		t.Fatal("keyframe push failed")
	}
	if q.Push(ch, &queued, refDelta, false) != RelayOK {
		t.Fatal("ref delta push failed")
	}
	bytesBefore := queued.Load()

	// Channel is now full: incoming H.264 non-ref frame should be dropped alone
	// without discarding the queued chain or requesting a keyframe.
	if got := q.Push(ch, &queued, nonRefH264, false); got != RelayOK {
		t.Fatalf("non-ref overflow returned %d, want RelayOK", got)
	}
	if len(ch) != 2 || queued.Load() != bytesBefore {
		t.Fatalf("queued chain disturbed: len=%d bytes=%d (want 2, %d)", len(ch), queued.Load(), bytesBefore)
	}
	if st := q.Stats(); st.Dropped != 1 || st.KeyRequests != 0 {
		t.Fatalf("unexpected stats after non-ref drop: %+v", st)
	}

	// Both queued frames must still be deliverable.
	for i := range 2 {
		if send, refresh := q.Take(ch, &queued, <-ch, now.Add(5*time.Millisecond)); !send || refresh != RelayOK {
			t.Fatalf("queued frame %d failed to deliver: send=%t refresh=%d", i, send, refresh)
		}
	}
	if queued.Load() != 0 {
		t.Fatalf("leaked queued bytes: %d", queued.Load())
	}

	// Reference chain is intact: another ref delta can be queued without a keyframe.
	if got := q.Push(ch, &queued, refDelta, false); got != RelayOK || len(ch) != 1 {
		t.Fatalf("post-drop ref delta failed: refresh=%d len=%d", got, len(ch))
	}

	// Byte-limit overflow with HEVC TRAIL_N also drops only the incoming non-ref frame.
	nonRefHEVC := makeRelayFrame(RelayFlagHEVC, []byte{0, 0, 0, 1, 0x00, 0x01, 0xcc}, now.Add(10*time.Millisecond))
	queued.Store(relayVideoBytes)
	if got := q.Push(ch, &queued, nonRefHEVC, false); got != RelayOK {
		t.Fatalf("HEVC non-ref byte overflow returned %d, want RelayOK", got)
	}
	if len(ch) != 1 || queued.Load() != relayVideoBytes {
		t.Fatalf("HEVC non-ref drop disturbed queue: len=%d bytes=%d", len(ch), queued.Load())
	}

	// Overflow with a reference delta must still discard the chain and request a keyframe.
	if got := q.Push(ch, &queued, refDelta, false); got != RelayCongested {
		t.Fatalf("ref delta overflow returned %d, want RelayCongested", got)
	}
	if len(ch) != 0 || q.Stats().KeyRequests != 1 {
		t.Fatalf("ref delta overflow did not reset chain: len=%d keyReqs=%d", len(ch), q.Stats().KeyRequests)
	}
}
