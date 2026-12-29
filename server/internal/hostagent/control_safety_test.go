package hostagent

import (
	"testing"
	"time"
)

func TestTextInjectionQueueSerializesAndBoundsWork(t *testing.T) {
	var queue textInjectionQueue
	started := make(chan int, maxPendingTextJobs+1)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	queue.submit(func() { started <- 0; <-release })
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first text job did not start")
	}
	for i := 1; i <= maxPendingTextJobs; i++ {
		if !queue.submit(func() { started <- i }) {
			t.Fatalf("job %d was rejected", i)
		}
	}
	if queue.submit(func() {}) || len(started) != 0 {
		t.Fatal("queue overflow or overlapping injection")
	}
	close(release)
	for i := 1; i <= maxPendingTextJobs; i++ {
		select {
		case got := <-started:
			if got != i {
				t.Fatalf("job %d ran before %d", got, i)
			}
		case <-time.After(time.Second):
			t.Fatalf("job %d did not run", i)
		}
	}
}
