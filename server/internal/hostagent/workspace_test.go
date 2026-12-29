package hostagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/relaywire"
)

func TestLaunchCatalog(t *testing.T) {
	raw := `[{"name":"Game","kind":"steam","target":"123456789"},{"name":"Dup","kind":"steam","target":"123456789"},
 {"name":"Bad","kind":"steam","target":"123 -foo"},{"name":"Bad","kind":"steam","target":"0"},
 {"name":"Bad","kind":"app","target":"test.exe"},{"name":"Bad","kind":"shell","target":"whoami"}]`
	catalog := launchCatalog(raw)
	if len(catalog) != 1 || catalog[0].Name != "Game" || len(catalog[0].ID) != 24 {
		t.Fatal(catalog)
	}
	data, _ := json.Marshal(catalog)
	if strings.Contains(string(data), "123456789") || strings.Contains(string(data), "target") {
		t.Fatal(string(data))
	}
	if len(launchCatalog("oops")) != 0 {
		t.Fatal("invalid config accepted")
	}
}

func TestWorkspaceControl(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{headless: true, toolMode: "workspace", rootCtx: context.Background(), relayCtrlCh: make(chan []byte, 1)}
	for _, kind := range []string{"fs.get", "key", "pty.open", "display.extend", "shortcut", "system.power"} {
		if a.permits(ps, kind) {
			t.Fatal(kind)
		}
	}
	for _, kind := range []string{"workspace.list", "app.start"} {
		if !a.permits(ps, kind) || a.permits(new(peerSession), kind) || a.permits(&peerSession{headless: true, toolMode: "files"}, kind) {
			t.Fatal(kind)
		}
	}
	a.handleControlPacket(ps, []byte(`{"type":"app.start","id":"unknown","target":"/bin/sh"}`))
	select {
	case msg := <-ps.relayCtrlCh:
		if !strings.Contains(string(msg), `"ok":false`) {
			t.Fatal(string(msg))
		}
	case <-time.After(time.Second):
		t.Fatal("missing error")
	}
}

func TestExtensionSettings(t *testing.T) {
	w, h, ok := extensionShortcut("xdesk.extend.1441.2561")
	if !ok {
		t.Fatal("missing shortcut")
	}
	if x, y := extensionSize(w, h); x != 1440 || y != 2560 {
		t.Fatal(x, y)
	}
	if x, y := extensionSize(7680, 4320); x != 3840 || y != 2160 {
		t.Fatal(x, y)
	}
	if x, y := extensionSize(-1, 0); x != 1920 || y != 1080 {
		t.Fatal(x, y)
	}
	if _, _, ok := extensionShortcut("Ctrl+Alt+Del"); ok {
		t.Fatal("intercepted unrelated shortcut")
	}
}

func TestWorkspaceRelay(t *testing.T) {
	sockets := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		sockets <- c
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := NewAgent(Config{ServerURL: srv.URL, EndpointKey: endpointkey.Generate(), Launchers: `[{"name":"Allowed","kind":"steam","target":"87654321"}]`})
	msg := signalingEnvelope{Type: "relay.request", From: "test", SessionID: "hl_test", Payload: json.RawMessage(`{"mode":"workspace"}`)}
	slot := a.reservePeer(ctx, msg)
	go a.connectPeer(slot, msg)
	var socket *websocket.Conn
	select {
	case socket = <-sockets:
	case <-ctx.Done():
		t.Fatal("relay connection timeout")
	}
	defer socket.Close()
	secure, err := relaywire.Connect(ctx, socket, "workspace/"+msg.SessionID, false, a.cfg.EndpointKey)
	if err != nil {
		t.Fatal(err)
	}
	deadline, _ := ctx.Deadline()
	socket.SetReadDeadline(deadline)
	read := func(want string) string {
		t.Helper()
		kind, raw, err := secure.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage || len(raw) < 2 || raw[0] != 3 {
			t.Fatalf("expected control packet %s: %v", want, err)
		}
		var packet struct{ Type string }
		if json.Unmarshal(raw[1:], &packet) != nil || packet.Type != want {
			t.Fatalf("unexpected %s", raw[1:])
		}
		return string(raw[1:])
	}
	send := func(s string) {
		t.Helper()
		if err := secure.WriteMessage(websocket.BinaryMessage, append([]byte{3}, s...)); err != nil {
			t.Fatal(err)
		}
	}
	read("session.ready")
	send(`{"type":"workspace.list"}`)
	catalog := read("workspace.list")
	if strings.Contains(catalog, "87654321") || !strings.Contains(catalog, "Allowed") {
		t.Fatal(catalog)
	}
	send(`{"type":"app.start","id":"unknown"}`)
	if msg := read("app.result"); !strings.Contains(msg, `"ok":false`) {
		t.Fatal(msg)
	}
	socket.Close()
	select {
	case <-slot.ctx.Done():
	case <-ctx.Done():
		t.Fatal("relay did not disconnect")
	}
}

func TestDisplayOperationAcknowledgesOnlyAfterWork(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ps := &peerSession{rootCtx: ctx, cancel: cancel, relayCtrlCh: make(chan []byte, 4)}
	a := &Agent{}
	release := make(chan struct{})
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	wait := release
	a.runDisplayOperation(ps, "create", func() { <-wait })
	a.runDisplayOperation(ps, "overlap", func() { t.Error("overlapping operation executed") })
	read := func(kind, id string) {
		t.Helper()
		select {
		case data := <-ps.relayCtrlCh:
			var packet struct{ Type, ID string }
			if err := json.Unmarshal(data[1:], &packet); err != nil || packet.Type != kind || packet.ID != id {
				t.Fatalf("unexpected control packet: %s", data)
			}
		case <-time.After(time.Second):
			t.Fatal("missing display operation reply")
		}
	}
	read("gp.notice", "")
	read("display.operation_done", "overlap")
	if !ps.extending.Load() {
		t.Fatal("original operation is no longer marked busy")
	}
	close(release)
	release = nil
	read("display.operation_done", "create")
	if ps.extending.Load() {
		t.Fatal("finished operation still marked busy")
	}
}
