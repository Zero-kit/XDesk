// Package relayqueue owns the bounded, ordered sender for one viewer relay connection.
package relayqueue

import (
	"bytes"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/stream"
)

const (
	MaxFrames = 256
	maxBytes  = 8 << 20 // Includes a full 4 MiB clipboard image after base64.
)

type Socket interface {
	SetWriteDeadline(time.Time) error
	WriteMessage(int, []byte) error
	Close() error
}

type frame struct {
	packet  []byte
	written chan struct{} // File producers need backpressure, UI events never wait.
	hover   bool
}

// Each connection owns exactly one writer. Never hold an input or session
// lock across a WebSocket write, and never replay queued input on a new route.
type Writer struct {
	conn    Socket
	queue   chan frame
	done    chan struct{}
	mu      sync.Mutex
	stopped bool
	hover   []byte // Last unsent absolute position, guarded by mu.
	bytes   atomic.Int64
}

func New(conn Socket, sent *atomic.Int64) *Writer {
	w := &Writer{conn: conn, queue: make(chan frame, MaxFrames), done: make(chan struct{})}
	go w.run(sent)
	return w
}

func (w *Writer) run(sent *atomic.Int64) {
	defer close(w.done)
	for frame := range w.queue {
		if frame.hover {
			// Claim this packet before handing its contents to the socket.
			// A later hover after a different event has its own queue slot.
			w.mu.Lock()
			if len(w.hover) > 0 && &w.hover[0] == &frame.packet[0] {
				w.hover = nil
			}
			w.mu.Unlock()
		}
		if w.conn.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil ||
			w.conn.WriteMessage(websocket.BinaryMessage, frame.packet) != nil {
			w.Stop()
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

func (w *Writer) Send(prefix byte, raw []byte) bool {
	if len(raw) == 0 || len(raw) >= maxBytes {
		return false
	}
	frame := frame{packet: make([]byte, 1+len(raw))}
	frame.packet[0] = prefix
	copy(frame.packet[1:], raw)
	if prefix == stream.RelayControl && (raw[0] == stream.FileChunkUpload || bytes.HasPrefix(raw, []byte(`{"type":"clipboard.files.chunk"`))) {
		frame.written = make(chan struct{})
	}
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return false
	}
	// Replaying stale positions after a stalled WS write adds latency and
	// can fill the queue ahead of a key-up. Only consecutive absolute
	// positions supersede each other. Deltas and controls are barriers.
	frame.hover = prefix == stream.RelayInput && len(raw) == stream.MouseAbsSize && raw[0] == stream.InputBinMouseAbs
	if frame.hover && w.hover != nil {
		copy(w.hover[1:], raw)
		w.mu.Unlock()
		return true
	}
	if len(w.queue) == cap(w.queue) || w.bytes.Load()+int64(len(frame.packet)) > maxBytes {
		// Never silently drop a key-up or reset. Tear down the failed route
		// so the host releases every held control when it retires this peer.
		w.stopped = true
		close(w.queue)
		w.mu.Unlock()
		go w.conn.Close()
		return false
	}
	w.bytes.Add(int64(len(frame.packet)))
	w.hover = nil
	if frame.hover {
		w.hover = frame.packet
	}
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

func (w *Writer) Stop() {
	w.mu.Lock()
	if !w.stopped {
		w.stopped = true
		close(w.queue)
	}
	w.mu.Unlock()
}

// Done closes after the last accepted write completes or the socket fails.
func (w *Writer) Done() <-chan struct{} { return w.done }

func (w *Writer) PendingBytes() int64 { return w.bytes.Load() }

// Close aborts an in-flight write. Stop alone lets the writer drain.
func (w *Writer) Close() error {
	w.Stop()
	return w.conn.Close()
}
