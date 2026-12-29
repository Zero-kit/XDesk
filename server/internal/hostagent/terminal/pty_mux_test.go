package terminal

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

func TestTerminalPeerLimit(t *testing.T) {
	messages := make(chan []byte, 2)
	ps := New(t.Context(), false, func(raw []byte) { messages <- raw }, func(string) {})
	ps.ptys = make(map[string]*ptySession)
	for i := 0; i < maxPeerPTYs; i++ {
		id := strconv.Itoa(i)
		ps.ptys[id] = &ptySession{id: id, done: make(chan struct{})}
	}
	defer ps.CloseAll()

	ps.Close("0")
	ps.Open("excess", 80, 24)
	select {
	case raw := <-messages:
		var msg struct {
			Type, ID  string
			ErrorCode string `json:"error_code"`
		}
		if json.Unmarshal(raw, &msg) != nil || msg.ErrorCode != "pty_limit" || msg.ID != "excess" || msg.Type != "pty.exit" {
			t.Fatalf("wrong limit response %s", raw)
		}
	default:
		t.Fatal("concurrent shell cap did not include cancelled launch")
	}
	ps.startPTY(ps.ptys["0"], 80, 24, func(int, int, bool) (ptyHandle, error) {
		t.Fatal("launched a cancelled PTY")
		return nil, nil
	})
	if len(ps.ptys) != maxPeerPTYs-1 {
		t.Fatal("cancelled launch leaked")
	}
}

type blockedPTYClose struct {
	ptyHandle
	release <-chan struct{}
}

func (p blockedPTYClose) Close() error {
	<-p.release
	return nil
}

func TestPTYInputOverflowDoesNotBlockControl(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	sess := &ptySession{handle: blockedPTYClose{release: release}, done: make(chan struct{}), input: make(chan []byte, 1)}
	sess.input <- []byte("queued")
	ps := &Manager{rootCtx: context.Background(), ptys: map[string]*ptySession{"test": sess}}
	returned := make(chan struct{})
	go func() {
		ps.Input("test", "eA==")
		close(returned)
	}()
	select {
	case <-returned:
		select {
		case <-sess.done:
			if sess.closeError != "pty_input_overflow" {
				t.Fatal(sess.closeError)
			}
		default:
			t.Fatal("overflow left a partially delivered terminal command active")
		}
	case <-time.After(time.Second):
		t.Fatal("overflow blocked control")
	}
}
