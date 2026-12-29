package hostagent

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestClosingOneTerminalKeepsOtherShellAlive(t *testing.T) {
	// Keep interactive shell startup independent of personal login scripts.
	if runtime.GOOS != "windows" {
		t.Setenv("SHELL", "/bin/sh")
	}
	open := func() ptyHandle {
		t.Helper()
		h, err := startLocalPTY(80, 24)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.Close(); h.Wait() })
		return h
	}
	first, second := open(), open()
	// Separate tool connections can use the same PTY id.
	a := &peerSession{ptys: map[string]*ptySession{"term_0": {handle: first, done: make(chan struct{})}}}
	b := &peerSession{ptys: map[string]*ptySession{"term_0": {handle: second, done: make(chan struct{})}}}
	a.closeAllPTYs()
	first.Wait()
	checkShellIO(t, b.ptys["term_0"].handle)
}

func checkShellIO(t *testing.T, h ptyHandle) {
	t.Helper()
	if err := h.Resize(100, 30); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}

	outCh := make(chan string, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := h.Read(buf)
			if n > 0 {
				outCh <- string(buf[:n])
			}
			if rerr != nil {
				close(outCh)
				return
			}
		}
	}()

	marker := "XDESK_PTY_TEST_OK"
	// The echoed input must not contain the completed marker.
	command := "echo XDESK_PTY_'TEST_OK'\nexit\n"
	if runtime.GOOS == "windows" {
		command = "echo ('XDESK_PTY_' + 'TEST_OK')\rexit\r"
	}
	if _, err := h.Write([]byte(command)); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	var acc bytes.Buffer
	deadline := time.After(5 * time.Second)
	for {
		select {
		case chunk, ok := <-outCh:
			if !ok {
				if !strings.Contains(acc.String(), marker) {
					t.Fatalf("expected output to contain %q, got %q", marker, acc.String())
				}
				return
			}
			acc.WriteString(chunk)

		case <-deadline:
			t.Fatalf("timed out waiting for PTY output, got %q", acc.String())
		}
	}
}
