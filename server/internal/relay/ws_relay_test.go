package relay

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
)

func TestWSRelayPairingAndIsolation(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	now := time.Now().Unix()
	_ = st.CreateUser(store.User{ID: "usr_a", Username: "alice", PasswordHash: "x", CreatedAt: now})
	_ = st.CreateUser(store.User{ID: "usr_b", Username: "bob", PasswordHash: "x", CreatedAt: now})

	mgr := auth.NewManager("test-ws-relay-secret", st)
	tokA, err := mgr.SignToken(auth.Claims{UserID: "usr_a", SessionID: "ses_a", Username: "alice"})
	if err != nil {
		t.Fatalf("sign token A: %v", err)
	}
	tokB, err := mgr.SignToken(auth.Claims{UserID: "usr_b", SessionID: "ses_b", Username: "bob"})
	if err != nil {
		t.Fatalf("sign token B: %v", err)
	}
	_ = st.CreateSession(store.Session{ID: "ses_a", UserID: "usr_a", TokenHash: auth.HashToken(tokA), CreatedAt: now, LastSeenAt: now})
	_ = st.CreateSession(store.Session{ID: "ses_b", UserID: "usr_b", TokenHash: auth.HashToken(tokB), CreatedAt: now, LastSeenAt: now})

	if _, err := st.UpsertDevice(store.Device{ID: "dev_a", UserID: "usr_a", Name: "Host", AllowRemoteControl: true}); err != nil {
		t.Fatal(err)
	}
	hostKey, err := mgr.HostCredential("usr_a", "dev_a")
	if err != nil {
		t.Fatal(err)
	}
	grant, err := mgr.VerifyHostCredential(hostKey)
	if err != nil {
		t.Fatal(err)
	}
	wsRelay := NewWSRelay(mgr)
	roomA, roomB := make(chan struct{}), make(chan struct{})
	wsRelay.AuthorizeDesktop = func(user, authSession, relaySession, role string) <-chan struct{} {
		if relaySession != "rel_1" {
			return nil
		}
		if user == "usr_a" && ((role == "controller" && authSession == "ses_a") || (role == "host" && authSession == grant.SessionID)) {
			return roomA
		}
		if user == "usr_b" && authSession == "ses_b" && role == "controller" {
			return roomB
		}
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ws/relay", wsRelay.ServeWS)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/relay"
	hdrA := http.Header{"Authorization": {"Bearer " + tokA}}
	hdrB := http.Header{"Authorization": {"Bearer " + tokB}}

	hostConn, _, err := websocket.DefaultDialer.Dial(wsURL+"?session_id=rel_1&role=host", http.Header{"Authorization": {"Bearer " + hostKey}})
	if err != nil {
		t.Fatalf("host dial: %v", err)
	}
	defer hostConn.Close()

	ctrlConn, _, err := websocket.DefaultDialer.Dial(wsURL+"?session_id=rel_1&role=controller", hdrA)
	if err != nil {
		t.Fatalf("controller dial: %v", err)
	}
	defer ctrlConn.Close()

	// Cross-user connection with same session_id goes to separate user namespace and cannot steal usr_a's session.
	otherConn, _, err := websocket.DefaultDialer.Dial(wsURL+"?session_id=rel_1&role=controller", hdrB)
	if err != nil {
		t.Fatalf("other user dial: %v", err)
	}
	defer otherConn.Close()

	a, _ := relaywire.New(true)
	b, _ := relaywire.New(false)
	ah, bh := a.Hello(), b.Hello()
	key := endpointkey.Generate()
	if a.Accept(bh, "desktop/rel_1", key) != nil || b.Accept(ah, "desktop/rel_1", key) != nil {
		t.Fatal("key agreement")
	}
	hostProof, err := a.Proof()
	if err != nil || b.Verify(hostProof) != nil {
		t.Fatal("host proof")
	}
	controllerProof, err := b.Proof()
	if err != nil || a.Verify(controllerProof) != nil {
		t.Fatal("controller proof")
	}
	payload, err := a.Seal([]byte{1, 1, 0, 0, 0, 0, 0, 0, 1, 0x65, 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := hostConn.WriteMessage(websocket.BinaryMessage, payload); err != nil {
		t.Fatalf("host write binary: %v", err)
	}

	_ = ctrlConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	mt, got, err := ctrlConn.ReadMessage()
	if err != nil {
		t.Fatalf("controller read binary: %v", err)
	}
	if mt != websocket.BinaryMessage || !bytes.Equal(got, payload) {
		t.Fatalf("unexpected relayed payload: mt=%d got=%v", mt, got)
	}

	inputPkt, err := b.Seal([]byte{4, 1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if err := ctrlConn.WriteMessage(websocket.BinaryMessage, inputPkt); err != nil {
		t.Fatalf("controller write input: %v", err)
	}
	_ = hostConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	mt2, got2, err := hostConn.ReadMessage()
	if err != nil {
		t.Fatalf("host read input: %v", err)
	}
	if mt2 != websocket.BinaryMessage || !bytes.Equal(got2, inputPkt) {
		t.Fatalf("unexpected relayed input: mt=%d got=%v", mt2, got2)
	}

	replacement, _, err := websocket.DefaultDialer.Dial(wsURL+"?session_id=rel_1&role=controller", hdrA)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	if err := replacement.WriteMessage(websocket.BinaryMessage, bh); err != nil {
		t.Fatal(err)
	}
	if _, got, err := hostConn.ReadMessage(); err != nil || !bytes.Equal(got, bh) {
		t.Fatalf("replacement input %q %v", got, err)
	}
	if err := hostConn.WriteMessage(websocket.BinaryMessage, payload); err != nil {
		t.Fatal(err)
	}
	_ = replacement.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, got, err := replacement.ReadMessage(); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("replacement video %v %v", got, err)
	}

	// Ensure usr_b did NOT receive usr_a's video frame.
	_ = otherConn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, _, err := otherConn.ReadMessage(); err == nil {
		t.Fatalf("cross-user connection should not receive another user's relay frames")
	}
}

func TestRelayMediaByteBudget(t *testing.T) {
	p := &relayPeer{
		hiCh:    make(chan relayMsg, 8),
		videoCh: make(chan relayMsg, 8),
		doneCh:  make(chan struct{}),
	}
	p.queued.Store(wsRelayMaxQueued - 1)
	if !p.enqueue(websocket.BinaryMessage, []byte{0x03}, nil) {
		t.Fatal("failed to enqueue within relay byte budget")
	}
	if reason := p.enqueueClass(websocket.BinaryMessage, []byte{0x03}, nil, relaywire.Control, 0); reason != "queue_bytes_limit" {
		t.Fatalf("relay byte budget reason = %q", reason)
	}
	if p.queued.Load() != wsRelayMaxQueued {
		t.Fatal("rejected frame leaked reservation")
	}
}

func TestRelayForwardingQueueFailureReasons(t *testing.T) {
	p := &relayPeer{hiCh: make(chan relayMsg, 1), bulkCh: make(chan relayMsg, 1), doneCh: make(chan struct{})}
	for _, tc := range []struct {
		lane byte
		want string
	}{
		{relaywire.Control, "high_queue_full"},
		{relaywire.Bulk, "bulk_queue_full"},
	} {
		packet := []byte{tc.lane}
		if reason := p.enqueueClass(websocket.BinaryMessage, packet, nil, tc.lane, 0); reason != "" {
			t.Fatalf("first packet on lane %d failed: %s", tc.lane, reason)
		}
		before := p.queued.Load()
		if reason := p.enqueueClass(websocket.BinaryMessage, packet, nil, tc.lane, 0); reason != tc.want || p.queued.Load() != before {
			t.Fatalf("full queue on lane %d: reason=%q queued=%d, want %q and %d", tc.lane, reason, p.queued.Load(), tc.want, before)
		}
	}
}

func TestOrderedToolRelay(t *testing.T) {
	sender := &relayPeer{doneCh: make(chan struct{})}
	peer := &relayPeer{doneCh: make(chan struct{}), bulkCh: make(chan relayMsg, 1)}
	large := append([]byte{3}, bytes.Repeat([]byte{1}, 32768)...)
	small := []byte{3, 2}
	if peer.enqueueOrdered(websocket.BinaryMessage, large, sender) != "" {
		t.Fatal("first packet")
	}
	sent := make(chan bool, 1)
	go func() { sent <- peer.enqueueOrdered(websocket.BinaryMessage, small, sender) == "" }()
	select {
	case <-sent:
		t.Fatal("full queue did not apply backpressure")
	case <-time.After(20 * time.Millisecond):
	}
	if !bytes.Equal((<-peer.bulkCh).data, large) || !<-sent || !bytes.Equal((<-peer.bulkCh).data, small) {
		t.Fatal("lost or reordered packet")
	}
}

func TestDesktopFileFIFO(t *testing.T) {
	sender := &relayPeer{doneCh: make(chan struct{})}
	p := &relayPeer{doneCh: make(chan struct{}), bulkCh: make(chan relayMsg, 1), hiCh: make(chan relayMsg, 1)}
	for _, packet := range [][]byte{
		[]byte("\x03" + `{"type":"fs.file.start"}`),
		append([]byte{3, 2}, bytes.Repeat([]byte{0}, 32768)...),
		{3, 2, 1, 65, 0, 0, 0, 1, 0},
		{3, 1, 1, 65, 0, 0, 0, 1, 0},
		[]byte("\x03" + `{"id":"a","type":"file.ack"}`),
	} {
		if !p.enqueue(websocket.BinaryMessage, packet, sender) || len(p.bulkCh) != 1 || !bytes.Equal((<-p.bulkCh).data, packet) {
			t.Fatal("file packet out of order")
		}
		p.queued.Add(-int64(len(packet)))
	}
	p.queued.Store(wsRelayMaxQueued)
	done := make(chan bool, 1)
	go func() { done <- p.enqueue(websocket.BinaryMessage, []byte{3, 2}, sender) }()
	select {
	case <-done:
		t.Fatal("did not wait for byte budget")
	case <-time.After(20 * time.Millisecond):
	}
	p.queued.Add(-wsRelayMaxQueued)
	select {
	case ok := <-done:
		if !ok || p.queued.Load() != 2 {
			t.Fatal("bad reservation")
		}
	case <-time.After(time.Second):
		t.Fatal("stalled after capacity freed")
	}
	if !p.enqueue(websocket.BinaryMessage, []byte{4, 0}, sender) || len(p.hiCh) != 1 {
		t.Fatal("input queued behind file")
	}
	close(sender.doneCh)
	if p.enqueue(websocket.BinaryMessage, []byte{3, 2}, sender) || p.queued.Load() != 4 {
		t.Fatal("sender cancellation leaked capacity")
	}
}

func TestKeyframeRequestQueueAccounting(t *testing.T) {
	p := &relayPeer{hiCh: make(chan relayMsg, 1), doneCh: make(chan struct{})}
	p.requestKeyframe(stream.RelayRetry)
	select {
	case request := <-p.hiCh:
		if p.queued.Load() != int64(len(request.data)) {
			t.Fatal("keyframe request was not counted in the queue")
		}
	default:
		t.Fatal("keyframe request was not queued")
	}
}

func TestOrderedRelayRejectsClosedSenderBeforeReservation(t *testing.T) {
	p := &relayPeer{doneCh: make(chan struct{}), bulkCh: make(chan relayMsg, 1)}
	sender := &relayPeer{doneCh: make(chan struct{})}
	close(sender.doneCh)
	if p.enqueueOrdered(websocket.BinaryMessage, []byte{3, 2}, sender) != "sender_closed" || len(p.bulkCh) != 0 || p.queued.Load() != 0 {
		t.Fatal("accepted a canceled sender into the fast path")
	}
}

func BenchmarkOrderedRelayUncongested(b *testing.B) {
	p := &relayPeer{doneCh: make(chan struct{}), bulkCh: make(chan relayMsg, 1)}
	sender := &relayPeer{doneCh: make(chan struct{})}
	data := make([]byte, 32768)
	data[0] = 3
	b.ReportAllocs()
	for b.Loop() {
		if p.enqueueOrdered(websocket.BinaryMessage, data, sender) != "" {
			b.Fatal("frame rejected")
		}
		p.queued.Add(-int64(len((<-p.bulkCh).data)))
	}
}
