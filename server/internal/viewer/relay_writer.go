package viewer

import (
	"bytes"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/stream"
)

const (
	relayPendingFrames = 256
	relayPendingBytes  = 8 << 20 // Includes a full 4 MiB clipboard image after base64.
)

type relaySocket interface {
	SetWriteDeadline(time.Time) error
	WriteMessage(int, []byte) error
	Close() error
}

type relayFrame struct {
	packet  []byte
	written chan struct{} // File producers need backpressure, UI events never wait.
}

// Each connection owns exactly one writer. Never hold an input or session
// lock across a WebSocket write, and never replay queued input on a new route.
type relayWriter struct {
	conn    relaySocket
	queue   chan relayFrame
	done    chan struct{}
	mu      sync.Mutex
	stopped bool
	bytes   atomic.Int64
}

func newRelayWriter(conn relaySocket, sent *atomic.Int64) *relayWriter {
	w := &relayWriter{conn: conn, queue: make(chan relayFrame, relayPendingFrames), done: make(chan struct{})}
	go w.run(sent)
	return w
}

func (w *relayWriter) run(sent *atomic.Int64) {
	defer close(w.done)
	for frame := range w.queue {
		if w.conn.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil ||
			w.conn.WriteMessage(websocket.BinaryMessage, frame.packet) != nil {
			w.stop()
			_ = w.conn.Close() // Wake the existing read/reconnect loop.
			return
		}
		sent.Add(1)
		w.bytes.Add(-int64(len(frame.packet)))
		if frame.written != nil {
			close(frame.written)
		}
	}
}

func (w *relayWriter) send(prefix byte, raw []byte) bool {
	if len(raw) == 0 || len(raw) >= relayPendingBytes {
		return false
	}
	frame := relayFrame{packet: make([]byte, 1+len(raw))}
	frame.packet[0] = prefix
	copy(frame.packet[1:], raw)
	if prefix == 3 && (raw[0] == stream.FileChunkUpload || bytes.HasPrefix(raw, []byte(`{"type":"clipboard.files.chunk"`))) {
		frame.written = make(chan struct{})
	}
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return false
	}
	if len(w.queue) == cap(w.queue) || w.bytes.Load()+int64(len(frame.packet)) > relayPendingBytes {
		// Never silently drop a key-up or reset. Tear down the failed route
		// so the host releases every held control when it retires this peer.
		w.stopped = true
		close(w.queue)
		w.mu.Unlock()
		go w.conn.Close()
		return false
	}
	w.bytes.Add(int64(len(frame.packet)))
	w.queue <- frame
	w.mu.Unlock()
	if frame.written != nil {
		select {
		case <-frame.written:
		case <-w.done:
			return false
		}
	}
	return true
}

func (w *relayWriter) stop() {
	w.mu.Lock()
	if !w.stopped {
		w.stopped = true
		close(w.queue)
	}
	w.mu.Unlock()
}

func (s *Session) closeRelay() {
	s.relayMu.Lock()
	w := s.relayWS
	s.relayWS = nil
	s.relayMu.Unlock()
	if w != nil {
		w.stop()
		_ = w.conn.Close()
	}
}

// Give already accepted releases a short opportunity to reach a healthy
// relay before hanging up. A broken connection must not delay cancellation.
func (s *Session) drainRelay() {
	s.relayMu.Lock()
	w := s.relayWS
	s.relayMu.Unlock()
	if w != nil {
		w.stop()
		select {
		case <-w.done:
		case <-time.After(100 * time.Millisecond):
		}
	}
}
