package microphone

import (
	"context"
	"encoding/binary"
	"sync/atomic"
	"testing"
	"time"
)

type source struct {
	rootCtx context.Context
	probing atomic.Bool
}

func (s *source) ActiveMicContext() context.Context {
	if s.probing.Load() {
		return nil
	}
	return s.rootCtx
}

type fakeMic struct {
	packets chan byte
	closed  chan struct{}
}

func (m *fakeMic) write(data []byte) bool {
	m.packets <- data[0]
	return data[0] != 9
}
func (m *fakeMic) close() { close(m.closed) }
func awaitMic[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal("microphone callback timeout")
	}
	var zero T
	return zero
}
func TestMicRouteAcknowledgesOnlyVirtualInput(t *testing.T) {
	p := &source{rootCtx: t.Context()}
	result := make(chan string, 3)
	ack := func(ok bool, reason string) bool {
		if ok {
			reason = "ready"
		}
		result <- reason
		return true
	}
	missing := Router{open: func(context.Context) micDevice { return nil }}
	missing.Start(p, 1, ack)
	if got := awaitMic(t, result); got != "unavailable" {
		t.Fatal(got)
	}
	m := &fakeMic{packets: make(chan byte, 10), closed: make(chan struct{})}
	r := Router{open: func(context.Context) micDevice { return m }}
	r.Start(p, 2, ack)
	if got := awaitMic(t, result); got != "ready" {
		t.Fatal(got)
	}
	other := &source{rootCtx: t.Context()}
	r.Start(other, 1, ack)
	if got := awaitMic(t, result); got != "busy" {
		t.Fatal(got)
	}
	r.Stop(other, 2)
	r.Stop(p, 1)
	frame := make([]byte, 5+micPCMBytes)
	frame[0] = Tag
	binary.BigEndian.PutUint32(frame[1:], 1)
	r.Push(p, frame)
	binary.BigEndian.PutUint32(frame[1:], 2)
	r.Push(other, frame)
	r.Push(p, frame[0:8])
	p.probing.Store(true)
	r.Push(p, frame)
	p.probing.Store(false)
	frame[5] = 7
	r.Push(p, frame)
	frame[5] = 9
	r.Push(p, frame)
	if got := awaitMic(t, m.packets); got != 7 {
		t.Fatal(got)
	}
	if got := awaitMic(t, m.packets); got != 9 {
		t.Fatal(got)
	}
	if got := awaitMic(t, result); got != "write" {
		t.Fatal(got)
	}
	awaitMic(t, m.closed)
}
func TestMicReleaseOnCancel(t *testing.T) {
	for _, Stop := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		p := &source{rootCtx: ctx}
		m := &fakeMic{closed: make(chan struct{})}
		r := Router{open: func(context.Context) micDevice { return m }}
		ready := make(chan bool, 1)
		r.Start(p, 12, func(ok bool, _ string) bool { ready <- ok; return true })
		if !awaitMic(t, ready) {
			t.Fatal("missing ack")
		}
		if Stop {
			r.Stop(p, 12)
		} else {
			cancel()
		}
		awaitMic(t, m.closed)
		cancel()
	}
}

func TestMicLeaseRenewedOnlyAfterWrite(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ps := &source{rootCtx: ctx}
	dev := &fakeMic{packets: make(chan byte, 2), closed: make(chan struct{})}
	r := Router{open: func(context.Context) micDevice { return dev }}
	replies := make(chan bool, 4)
	r.Start(ps, 42, func(ok bool, _ string) bool { replies <- ok; return true })
	if !awaitMic(t, replies) {
		t.Fatal("missing ready")
	}
	time.Sleep(micHeartbeat + 10*time.Millisecond)
	if len(replies) != 0 {
		t.Fatal("renewed without a write")
	}
	pcm := make([]byte, micPCMBytes+5)
	pcm[0] = Tag
	binary.BigEndian.PutUint32(pcm[1:], 42)
	r.Push(ps, pcm)
	awaitMic(t, dev.packets)
	if !awaitMic(t, replies) {
		t.Fatal("missing renewal")
	}
	r.Stop(ps, 42)
	awaitMic(t, dev.closed)
}
