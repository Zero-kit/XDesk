package hostagent

import (
	"context"
	"encoding/binary"
	"testing"
	"time"
)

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
	p := &peerSession{rootCtx: t.Context()}
	result := make(chan string, 3)
	ack := func(ok bool, reason string) bool {
		if ok {
			reason = "ready"
		}
		result <- reason
		return true
	}
	missing := micRouter{open: func(context.Context) micDevice { return nil }}
	missing.start(p, 1, ack)
	if got := awaitMic(t, result); got != "unavailable" {
		t.Fatal(got)
	}
	m := &fakeMic{packets: make(chan byte, 10), closed: make(chan struct{})}
	r := micRouter{open: func(context.Context) micDevice { return m }}
	r.start(p, 2, ack)
	if got := awaitMic(t, result); got != "ready" {
		t.Fatal(got)
	}
	other := &peerSession{rootCtx: t.Context()}
	r.start(other, 1, ack)
	if got := awaitMic(t, result); got != "busy" {
		t.Fatal(got)
	}
	r.stop(other, 2)
	r.stop(p, 1)
	frame := make([]byte, 5+micPCMBytes)
	frame[0] = micTag
	binary.BigEndian.PutUint32(frame[1:], 1)
	r.push(p, frame)
	binary.BigEndian.PutUint32(frame[1:], 2)
	r.push(other, frame)
	r.push(p, frame[0:8])
	p.probing.Store(true)
	r.push(p, frame)
	p.probing.Store(false)
	frame[5] = 7
	r.push(p, frame)
	frame[5] = 9
	r.push(p, frame)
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
	for _, stop := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		p := &peerSession{rootCtx: ctx}
		m := &fakeMic{closed: make(chan struct{})}
		r := micRouter{open: func(context.Context) micDevice { return m }}
		ready := make(chan bool, 1)
		r.start(p, 12, func(ok bool, _ string) bool { ready <- ok; return true })
		if !awaitMic(t, ready) {
			t.Fatal("missing ack")
		}
		if stop {
			r.stop(p, 12)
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
	ps := &peerSession{rootCtx: ctx}
	dev := &fakeMic{packets: make(chan byte, 2), closed: make(chan struct{})}
	r := micRouter{open: func(context.Context) micDevice { return dev }}
	replies := make(chan bool, 4)
	r.start(ps, 42, func(ok bool, _ string) bool { replies <- ok; return true })
	if !awaitMic(t, replies) {
		t.Fatal("missing ready")
	}
	time.Sleep(micHeartbeat + 10*time.Millisecond)
	if len(replies) != 0 {
		t.Fatal("renewed without a write")
	}
	pcm := make([]byte, micPCMBytes+5)
	pcm[0] = micTag
	binary.BigEndian.PutUint32(pcm[1:], 42)
	r.push(ps, pcm)
	awaitMic(t, dev.packets)
	if !awaitMic(t, replies) {
		t.Fatal("missing renewal")
	}
	r.stop(ps, 42)
	awaitMic(t, dev.closed)
}
