package relayqueue

import (
	"io"
	"sync/atomic"
	"testing"
	"time"
	"xdesk/server/internal/stream"
)

type blockedSocket struct {
	writing chan struct{}
	closed  chan struct{}
}

func (s *blockedSocket) SetWriteDeadline(time.Time) error { return nil }
func (s *blockedSocket) WriteMessage(_ int, _ []byte) error {
	close(s.writing)
	<-s.closed
	return io.ErrClosedPipe
}
func (s *blockedSocket) Close() error {
	select {
	case <-s.closed:
	default:
		close(s.closed)
	}
	return nil
}

func TestCloseUnblocksFileSender(t *testing.T) {
	c := &blockedSocket{writing: make(chan struct{}), closed: make(chan struct{})}
	var sent atomic.Int64
	w := New(c, &sent)
	result := make(chan bool, 1)
	go func() { result <- w.Send(stream.RelayControl, []byte{stream.FileChunkUpload, 1}) }()
	select {
	case <-c.writing:
	case <-time.After(time.Second):
		t.Fatal("writer did not start")
	}
	select {
	case <-result:
		t.Fatal("file send completed before socket write")
	default:
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-result:
		if ok || sent.Load() != 0 {
			t.Fatal("failed file send counted as delivered")
		}
	case <-time.After(time.Second):
		t.Fatal("file send did not unblock")
	}
	if w.Send(stream.RelayInput, []byte{1}) {
		t.Fatal("accepted write after close")
	}
}
