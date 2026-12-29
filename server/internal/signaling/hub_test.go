package signaling

import (
	"sync"
	"testing"
)

func TestConcurrentSendAndDisconnect(t *testing.T) {
	h := NewHub(nil, nil)
	p := &peer{sendCh: make(chan []byte, 64), done: make(chan struct{})}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 100; j++ {
				h.trySend(p, []byte("msg"))
			}
		}()
	}
	close(start)
	p.stop()
	wg.Wait()
	n := len(p.sendCh)
	h.trySend(p, []byte("late"))
	if len(p.sendCh) != n {
		t.Fatal("accepted late message")
	}
}

func TestFullSignalingQueueStopsPeer(t *testing.T) {
	h := NewHub(nil, nil)
	p := &peer{sendCh: make(chan []byte, 1), done: make(chan struct{})}
	if !h.trySend(p, []byte("first")) {
		t.Fatal("first message was rejected")
	}
	if h.trySend(p, []byte("rtc.offer")) {
		t.Fatal("overflow reported success")
	}
	select {
	case <-p.done:
	default:
		t.Fatal("slow peer remained connected")
	}
	p.stop()
	<-p.sendCh
	if h.trySend(p, []byte("late")) {
		t.Fatal("accepted a message after disconnect")
	}
}
