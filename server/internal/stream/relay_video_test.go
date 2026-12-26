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
	if send, req := q.Take(ch, &queued, old, now.Add(time.Second)); send || req {
		t.Fatal("superseded frame affected new key")
	}
	if len(ch) != 1 {
		t.Fatal("key lost")
	}
	if send, req := q.Take(ch, &queued, <-ch, now.Add(time.Second)); !send || req || queued.Load() != 0 {
		t.Fatal("dropped final idle desktop update")
	}
}

func TestRelayVideoRetryThrottled(t *testing.T) {
	var q RelayVideoQueue[queueFrame]
	var queued atomic.Int64
	ch := make(chan queueFrame, 1)
	now := time.Unix(1000, 0)
	q.Push(ch, &queued, queueFrame{now}, false)
	if !q.Push(ch, &queued, queueFrame{now}, false) {
		t.Fatal("initial request missing")
	}
	if q.Push(ch, &queued, queueFrame{now.Add(900 * time.Millisecond)}, false) {
		t.Fatal("request repeated too early")
	}
	if !q.Push(ch, &queued, queueFrame{now.Add(time.Second)}, false) || len(ch) != 0 || queued.Load() != 0 {
		t.Fatal("missing retry or sent a dependent frame")
	}
}
