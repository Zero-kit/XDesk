package hostagent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSharedTerminalConnection(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Setenv("SHELL", "/bin/sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ps := &peerSession{rootCtx: ctx, headless: true, toolMode: "terminal", relayCtrlCh: make(chan []byte, 64)}
	defer ps.closeAllPTYs()
	a := new(Agent)
	a.handlePTYOpen(ps, "first", 80, 24)
	a.handlePTYOpen(ps, "second", 80, 24)
	a.handlePTYOpen(ps, "second", 80, 24)
	type packet struct{ Type, ID, Data, Error, ErrorCode string }
	next := func() packet {
		t.Helper()
		select {
		case b := <-ps.relayCtrlCh:
			var p packet
			if len(b) < 2 || b[0] != 3 || json.Unmarshal(b[1:], &p) != nil {
				t.Fatalf("unexpected control response %q", b)
			}
			return p
		case <-ctx.Done():
			t.Fatal("terminal handshake/output timed out")
			return packet{}
		}
	}
	opened := make(map[string]bool)
	for len(opened) < 2 {
		p := next()
		if p.Type == "pty.exit" {
			t.Fatalf("shell failed: %+v", p)
		}
		if p.Type == "pty.opened" {
			if opened[p.ID] {
				t.Fatalf("duplicate shell %s", p.ID)
			}
			opened[p.ID] = true
		}
	}
	if !opened["first"] || !opened["second"] {
		t.Fatal(opened)
	}
	a.handlePTYClose(ps, "first")
	a.handlePTYResize(ps, "second", 90, 30)
	command := "echo XDESK_PTY_'ALIVE'\nexit\n"
	if runtime.GOOS == "windows" {
		command = "echo ('XDESK_PTY_' + 'ALIVE')\rexit\r"
	}
	a.handlePTYInput(ps, "second", base64.StdEncoding.EncodeToString([]byte(command)))
	var output strings.Builder
	for {
		p := next()
		if p.Type == "pty.opened" {
			t.Fatalf("duplicate shell %s", p.ID)
		}
		if p.ID != "second" {
			continue
		}
		if p.Type == "pty.exit" {
			break
		}
		if p.Type == "pty.output" {
			chunk, err := base64.StdEncoding.DecodeString(p.Data)
			if err != nil {
				t.Fatal(err)
			}
			output.Write(chunk)
		}
	}
	if !strings.Contains(output.String(), "XDESK_PTY_ALIVE") {
		t.Fatal("surviving shell did not receive input")
	}
}

func TestTerminalPeerLimit(t *testing.T) {
	ps := &peerSession{rootCtx: t.Context(), headless: true, toolMode: "terminal", relayCtrlCh: make(chan []byte, 2), ptys: make(map[string]*ptySession)}
	for i := 0; i < maxPeerPTYs; i++ {
		id := strconv.Itoa(i)
		ps.ptys[id] = &ptySession{id: id, done: make(chan struct{})}
	}
	defer ps.closeAllPTYs()
	a := new(Agent)
	a.handlePTYClose(ps, "0")
	a.handlePTYOpen(ps, "excess", 80, 24)
	select {
	case raw := <-ps.relayCtrlCh:
		var msg struct {
			Type, ID  string
			ErrorCode string `json:"error_code"`
		}
		if json.Unmarshal(raw[1:], &msg) != nil || msg.ErrorCode != "pty_limit" || msg.ID != "excess" || msg.Type != "pty.exit" {
			t.Fatalf("wrong limit response %s", raw)
		}
	default:
		t.Fatal("concurrent shell cap did not include cancelled launch")
	}
	a.startPTY(ps, ps.ptys["0"], 80, 24, func(int, int) (ptyHandle, error) {
		t.Fatal("launched a cancelled PTY")
		return nil, nil
	})
	if len(ps.ptys) != maxPeerPTYs-1 {
		t.Fatal("cancelled launch leaked")
	}
}
