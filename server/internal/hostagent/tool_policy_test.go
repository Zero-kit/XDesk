package hostagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"testing"
	"time"
)

func TestAdvertisedToolPermissions(t *testing.T) {
	a := new(Agent)
	a.cfg.ServerURL, a.cfg.DeviceID = "https://desk.test", "desk&terminal=true"
	for _, disabled := range []bool{true, false} {
		a.cfg.DisableFiles = disabled
		a.cfg.AllowTerminal = !disabled
		endpoint, err := url.Parse(a.signalingURL())
		if err != nil {
			t.Fatal(err)
		}
		query := endpoint.Query()
		if query.Get("account_access") != "1" || query.Get("device_id") != a.cfg.DeviceID {
			t.Fatal("lost host identity")
		}
		for _, tool := range []string{"files", "terminal"} {
			if len(query[tool]) != 1 || query.Get(tool) != strconv.FormatBool(a.toolDenied(tool) == "") {
				t.Fatalf("hint differs from host policy for %s", tool)
			}
		}
	}
}

func TestToolPermissions(t *testing.T) {
	a := new(Agent)
	files := &peerSession{headless: true, toolMode: "files"}
	term := &peerSession{headless: true, toolMode: "terminal"}
	desktop := new(peerSession)
	if a.permits(term, "pty.open") || !a.permits(files, "fs.get") || !a.permits(desktop, "fs.get") {
		t.Fatal("unexpected default permissions")
	}
	a.cfg.AllowTerminal = true
	for _, k := range []string{"pty.open", "pty.resize", "pty.input", "pty.close"} {
		if a.permits(files, k) || a.permits(desktop, k) {
			t.Fatal("terminal outside dedicated session", k)
		}
		if a.toolDenied("terminal") == "" && !a.permits(term, k) {
			t.Fatal("missing terminal operation", k)
		}
	}
	for _, k := range []string{"key", "system.power", "stream.prefs", "privacy.toggle", "new.unsupported"} {
		if a.permits(term, k) || a.permits(files, k) {
			t.Fatal("desktop operation in tool session", k)
		}
	}
	a.cfg.DisableFiles = true
	for _, k := range []string{"fs.get", "fs.delete", "file.chunk", "file.start"} {
		if a.permits(files, k) || a.permits(desktop, k) || a.permits(term, k) {
			t.Fatal("unauthorized file operation", k)
		}
	}
}

func TestToolRelayPing(t *testing.T) {
	a := new(Agent)
	for _, mode := range []string{"terminal", "files", "workspace"} {
		ps := &peerSession{headless: true, toolMode: mode, rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 2)}
		a.handleControlPacket(ps, []byte(`{"type":"relay.ping","ts":1.25}`))
		if len(ps.relayCtrlCh) != 1 {
			t.Fatalf("%s: expected one control reply", mode)
		}
		raw := <-ps.relayCtrlCh
		var reply struct {
			Type string
			TS   float64
		}
		if len(raw) < 2 || raw[0] != 3 || json.Unmarshal(raw[1:], &reply) != nil || reply.Type != "relay.pong" || reply.TS != 1.25 {
			t.Fatalf("%s: invalid relay.pong", mode)
		}
	}
}

func TestToolQueueDelayedReader(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ps := &peerSession{headless: true, rootCtx: ctx, cancel: cancel, relayCtrlCh: make(chan []byte, 128)}
	a := new(Agent)
	payload := func(i int) []byte {
		if i == 130 {
			return []byte(`{"type":"pty.exit"}`)
		}
		return []byte(fmt.Sprintf(`{"type":"file.probe.res","offset":%d}`, i))
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 131; i++ {
			a.sendCtrlJSON(ps, payload(i))
		}
	}()
	select {
	case <-done:
		t.Fatal("queue silently discarded the overflow")
	case <-time.After(20 * time.Millisecond):
	}
	for i := 0; i < 131; i++ {
		select {
		case msg := <-ps.relayCtrlCh:
			if !bytes.Equal(msg, append([]byte{3}, payload(i)...)) {
				t.Fatal("out of order", i)
			}
		case <-ctx.Done():
			t.Fatal("missing packet", i)
		}
	}
	<-done
}

func TestToolQueueCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ps := &peerSession{headless: true, rootCtx: ctx, cancel: cancel, relayCtrlCh: make(chan []byte)}
	done := make(chan struct{})
	go func() { new(Agent).sendCtrlJSON(ps, []byte("data")); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked sender leaked")
	}
}
