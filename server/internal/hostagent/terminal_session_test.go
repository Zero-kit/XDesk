package hostagent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"runtime"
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
	a := NewAgent(Config{AllowTerminal: true})
	slot := a.reservePeer(ctx, signalingEnvelope{Type: "relay.request", From: "terminal", SessionID: "hl_test"})
	ps := &peerSession{rootCtx: slot.ctx, cancel: slot.cancel, headless: true, toolMode: "terminal", relayCtrlCh: make(chan []byte, 64)}
	if !a.attachPeer(slot, ps) {
		t.Fatal("attach terminal")
	}
	defer a.retirePeer(slot)
	ps.terminal.Open("first", 80, 24)
	ps.terminal.Open("second", 80, 24)
	ps.terminal.Open("second", 80, 24)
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
	ps.terminal.Close("first")
	ps.terminal.Resize("second", 90, 30)
	command := "echo XDESK_PTY_'ALIVE'\nexit\n"
	if runtime.GOOS == "windows" {
		command = "echo ('XDESK_PTY_' + 'ALIVE')\rexit\r"
	}
	ps.terminal.Input("second", base64.StdEncoding.EncodeToString([]byte(command)))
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
