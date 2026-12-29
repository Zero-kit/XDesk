//go:build darwin || linux

package hostagent

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestUnixPTYCloseUnblocksReadAfterResize(t *testing.T) {
	master, slave, err := openUnixPTY()
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	pty := &unixPTY{master: master}
	defer pty.Close()
	if err := pty.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	// Keep the slave open and idle so the read only ends when the master closes.
	if err := master.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("master must remain pollable after resize: %v", err)
	}
	started := make(chan struct{})
	readDone := make(chan error, 1)
	go func() {
		close(started)
		var buf [1]byte
		_, err := pty.Read(buf[:])
		readDone <- err
	}()
	<-started
	if err := pty.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-readDone:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("read returned %v, want closed file", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("close did not wake PTY reader")
	}
}
