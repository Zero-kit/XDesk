package qstream

import (
	"context"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestClientFlowControlledWrites(t *testing.T) {
	cert, fingerprint, err := GeneratePinnedCert()
	if err != nil {
		t.Fatal(err)
	}
	cfg := QUICConfig()
	cfg.InitialStreamReceiveWindow, cfg.MaxStreamReceiveWindow = 4096, 4096
	listener, err := quic.ListenAddr("127.0.0.1:0", ServerTLSConfig(cert), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Authenticate, then stop consuming the reliable stream.
	accepted := make(chan quic.Connection, 1)
	go func() {
		conn, _, _ := AcceptAuthenticated(ctx, listener, "test")
		accepted <- conn
	}()
	dropped := make(chan error, 2)
	cc, err := DialHappyEyeballs(ctx, []string{listener.Addr().String()}, fingerprint, "test",
		nil, nil, nil, func(err error) { dropped <- err })
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	host := <-accepted
	if host == nil {
		t.Fatal("authentication failed")
	}
	defer host.CloseWithError(0, "")
	// The oversized input must fall back from DATAGRAM. Both writers share
	// one stalled stream and must return in a single timeout interval.
	payload := make([]byte, 64*1024)
	done := make(chan error, 2)
	go func() { done <- cc.SendInput(payload) }()
	go func() { done <- cc.SendCtrl(payload) }()
	timeout := time.After(3 * time.Second)
	for range 2 {
		select {
		case err := <-done:
			if !errors.Is(err, os.ErrDeadlineExceeded) && !errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected write result: %v", err)
			}
		case <-timeout:
			t.Fatal("write stalled past the shared deadline")
		}
	}
	select {
	case err := <-dropped:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("disconnect error = %v", err)
		}
	case <-timeout:
		t.Fatal("no disconnect after deadline")
	}
	cc.Close()
	cc.handleDrop(io.EOF)
	if len(dropped) != 0 {
		t.Fatal("duplicate disconnect")
	}
}

type clientWriteStream struct {
	quic.Stream
	deadline time.Time
	kinds    []byte
	broken   bool
}

func (s *clientWriteStream) SetWriteDeadline(d time.Time) error {
	s.deadline = d
	return nil
}

func (s *clientWriteStream) Write(p []byte) (int, error) {
	s.kinds = append(s.kinds, p[0])
	if s.broken {
		return len(p) - 1, nil
	}
	return len(p), nil
}

type clientWriteConn struct {
	quic.Connection
	closes atomic.Int32
}

func (*clientWriteConn) SendDatagram([]byte) error { return io.ErrClosedPipe }
func (c *clientWriteConn) CloseWithError(quic.ApplicationErrorCode, string) error {
	c.closes.Add(1)
	return nil
}

func TestClientShortWriteFencesBothWriters(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, stream := &clientWriteConn{}, &clientWriteStream{}
	cc := &ClientConn{conn: conn, ctrlStream: stream, ctx: ctx, cancel: cancel}
	reenter := make(chan struct{})
	done := make(chan error, 2)
	cc.onDisconnect = func(err error) {
		// A disconnect handler may need a caller lock before closing the
		// session or attempting another control write.
		<-reenter
		cc.Close()
		if cc.SendCtrl([]byte{1}) == nil {
			err = nil
		}
		done <- err
	}
	for i, send := range []func([]byte) error{cc.SendCtrl, cc.SendInput} {
		before := time.Now()
		if err := send([]byte{1}); err != nil {
			t.Fatal(err)
		}
		if d := stream.deadline; d.Before(before.Add(2*time.Second)) || d.After(time.Now().Add(2*time.Second)) {
			t.Fatalf("write %d deadline = %v", i, d)
		}
	}
	stream.broken = true
	go func() {
		done <- cc.SendInput([]byte{2})
		close(reenter)
	}()
	for range 2 {
		select {
		case err := <-done:
			if !errors.Is(err, io.ErrShortWrite) {
				t.Fatalf("short write = %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("disconnect blocked a writer or reentrant Close")
		}
	}
	if conn.closes.Load() != 1 || string(stream.kinds) != string([]byte{MsgCtrl, MsgInput, MsgInput}) {
		t.Fatalf("closes = %d, written records = %v", conn.closes.Load(), stream.kinds)
	}
}
