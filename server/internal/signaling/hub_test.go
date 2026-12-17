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
	close(p.done)
	wg.Wait()
	n := len(p.sendCh)
	h.trySend(p, []byte("late"))
	if len(p.sendCh) != n {
		t.Fatal("accepted late message")
	}
}
