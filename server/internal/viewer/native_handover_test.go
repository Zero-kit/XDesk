package viewer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/quic-go/quic-go"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/viewer/decoder"
	"xdesk/server/internal/viewer/relayqueue"
)

func TestNativeRelayUpgradesToQUICAndResumesAfterDrop(t *testing.T) {
	t.Run("AVC_disconnect", func(t *testing.T) { testNativeRelayHandover(t, false, false, false) })
	t.Run("HEVC_decoder_stall", func(t *testing.T) { testNativeRelayHandover(t, true, true, false) })
}

func TestNativeRelayReopensImmediatelyAfterRetiredDirectDrop(t *testing.T) {
	testNativeRelayHandover(t, true, false, true)
}

func TestReconnectOwnsPromotedRouteCleanup(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	child := NewSession(Config{}, Callbacks{})
	root.begin(t.Context())
	child.begin(root.ctx)
	t.Cleanup(root.Close)
	m := root.handover
	m.trial, m.done = child, make(chan struct{})
	m.active.Store(child)
	m.failures = 2
	root.Reconnect()
	if child.ctx.Err() == nil || root.ctx.Err() != nil || !root.attempt.Load().switchRoute.Load() {
		t.Fatal("manual reconnect did not stop the direct route and preserve the root")
	}
	select {
	case <-root.reconnectCh:
	default:
		t.Fatal("manual reconnect did not request redial")
	}
	root.Reconnect()
	root.completeNativeDirect(child, context.Canceled)
	if root.routed() != root || m.trial != nil || m.failures != 0 || root.retryViaRelay.Load() || len(root.reconnectCh) != 0 {
		t.Fatal("retiring direct route triggered a duplicate reconnect or automatic relay fallback")
	}
}

func testNativeRelayHandover(t *testing.T, hevc, stall, retire bool) {
	t.Helper()
	key := endpointkey.Generate()
	flags := byte(1)
	idr := []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 0x22}
	delta := []byte{0, 0, 1, 0x41, 0x24}
	if hevc {
		flags |= 2
		idr = []byte{0, 0, 1, 64, 1, 0, 0, 1, 66, 1, 0, 0, 1, 68, 1, 0, 0, 1, 38, 1, 0x22}
		delta = []byte{0, 0, 1, 2, 1, 0x24}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cert, fingerprint, err := qstream.GeneratePinnedCert()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := quic.ListenAddr("127.0.0.1:0", qstream.ServerTLSConfig(cert), qstream.QUICConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	original := make(chan string, 1)
	retired := make(chan signalingMsg, 1)
	answer := make(chan struct{})
	host := make(chan *qstream.HostConn, 1)
	promoted := make(chan struct{}, 1)
	standby := make(chan bool, 4)
	frames := make(chan byte, 8)
	type relayInput struct {
		Session string
		Kind    string `json:"type"`
		Key     uint16 `json:"vk"`
		KeyDown bool   `json:"down"`
		Button  int    `json:"btn"`
		BtnDown bool   `json:"dn"`
	}
	inputs := make(chan relayInput, 8)
	upgrader := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if conn.WriteJSON(map[string]any{"type": "ws.ready", "to": "peer"}) != nil {
			return
		}
		var offer signalingMsg
		if conn.ReadJSON(&offer) != nil {
			return
		}
		switch offer.Type {
		case "relay.request":
			original <- offer.SessionID
		case "quic.offer":
			select {
			case initial := <-original:
				if !offer.Candidate || offer.CandidateFor != initial || offer.SessionID == initial {
					t.Error("direct candidate does not reference the live relay attempt")
					return
				}
			case <-ctx.Done():
				return
			}
			var request struct {
				Token string `json:"auth_token"`
				Opus  bool   `json:"opus_datagrams"`
			}
			plain, err := endpointkey.Open(key, offer.SessionID, offer.Type, offer.Payload)
			if err != nil || json.Unmarshal(plain, &request) != nil || request.Token == "" {
				t.Error("invalid QUIC authentication request")
				return
			}
			raw, _ := json.Marshal(map[string]any{
				"endpoints": []string{listener.Addr().String()}, "cert_sha256": fingerprint,
				"auth_token": request.Token, "opus_datagrams": request.Opus,
			})
			select {
			case <-answer:
			case <-ctx.Done():
				return
			}
			sealed, err := endpointkey.Seal(key, offer.SessionID, "quic.answer", raw)
			if err != nil || conn.WriteJSON(signalingMsg{Type: "quic.answer", SessionID: offer.SessionID, Payload: sealed}) != nil {
				return
			}
			hc, err := qstream.AcceptHost(ctx, listener, request.Token, func(raw []byte) {
				var packet struct{ Type string }
				if json.Unmarshal(raw, &packet) == nil && packet.Type == "stream.promote" {
					promoted <- struct{}{}
				}
			}, nil, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer hc.Close()
			host <- hc
		default:
			t.Errorf("unexpected offer %s", offer.Type)
			return
		}
		for {
			var next signalingMsg
			if conn.ReadJSON(&next) != nil {
				return
			}
			if next.Type == "rtc.hangup" && next.SuccessorSessionID != "" {
				retired <- next
			}
		}
	})
	mux.HandleFunc("/ws/relay", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		secure, err := relaywire.Connect(r.Context(), conn, "desktop/"+r.URL.Query().Get("session_id"), true, key)
		if err != nil {
			return
		}

		send := func(data []byte) { _ = secure.WriteMessage(websocket.BinaryMessage, data) }
		send(append([]byte{3}, []byte(`{"type":"displays.list","active_id":1,"displays":[{"id":1,"is_main":true}]}`)...))
		send(append([]byte{3}, []byte(`{"type":"privacy.state","enabled":true,"complete":true}`)...))
		send([]byte{1, flags, 0, 0, 0, 0, 0x21})
		for {
			_, data, err := secure.ReadMessage()
			if err != nil {
				return
			}
			if len(data) < 2 || data[0] != 3 {
				continue
			}
			var packet struct {
				Type    string
				Standby bool
				TS      int64
			}
			if json.Unmarshal(data[1:], &packet) != nil {
				continue
			}
			switch packet.Type {
			case "key", "mb":
				var input relayInput
				if err := json.Unmarshal(data[1:], &input); err != nil {
					t.Error(err)
					return
				}
				input.Session = r.URL.Query().Get("session_id")
				inputs <- input
			case "relay.ping":
				pong, _ := json.Marshal(map[string]any{"type": "relay.pong", "ts": packet.TS})
				send(append([]byte{3}, pong...))
			case "stream.standby":
				standby <- packet.Standby
				if !packet.Standby {
					send([]byte{1, flags, 0, 0, 0, 0, 0x23})
				}
			}
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	// A video-only viewer has no Opus callback. Test both negotiated modes.
	var play func([]int16)
	if hevc {
		play = func([]int16) {}
	}
	root := NewSession(Config{ServerURL: server.URL, EndpointKey: key, DeviceID: "test", ParallelDirect: true, WaitForPresentation: true}, Callbacks{
		OnPCM: play,
		OnVideoFrame: func(frame []byte, _ string) {
			frames <- frame[len(frame)-1]
		},
	})
	root.StartAsync(ctx)
	defer root.Close()
	expectFrame := func(lastByte byte) {
		t.Helper()
		select {
		case got := <-frames:
			if got != lastByte {
				t.Fatalf("frame ended with %x, want %x", got, lastByte)
			}
		case <-ctx.Done():
			t.Fatalf("missing frame %x", lastByte)
		}
	}
	expectFrame(0x21)
	if !root.privacyMode.Load() {
		t.Fatal("missing host blackout state on the initial relay")
	}
	root.VideoPresented()
	// Even if auto mode promotes on its very first stats tick, the relay
	// should have received a ping while it was still carrying the picture.
	deadline := time.Now().Add(750 * time.Millisecond)
	for root.MetricsData(0, 0).RTTMs < 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if root.MetricsData(0, 0).RTTMs < 0 {
		t.Fatal("automatic mode did not measure the active video relay")
	}
	root.SendGamepadState(0, 1, 0, 0, 0, 0, 0, 0)
	if root.nativeHandoverIdle() {
		t.Fatal("held gamepad should defer probing")
	}
	root.SendGamepadState(0, 0, 2, 0, 1200, -100, 0, 0)
	if !root.nativeHandoverIdle() {
		t.Fatal("centered gamepad should allow probing")
	}
	root.probeNativeDirect(time.Now().Add(4 * time.Second))
	root.handover.mu.Lock()
	trial := root.handover.trial
	root.handover.mu.Unlock()
	if trial == nil {
		t.Fatal("missing direct probe")
	}
	// Delay publishing the QUIC connection until its reader has received the
	// only IDR. A static desktop can go many seconds without another one.
	trial.quicMu.Lock()
	close(answer)
	var direct *qstream.HostConn
	select {
	case direct = <-host:
	case <-ctx.Done():
		trial.quicMu.Unlock()
		t.Fatal("QUIC candidate did not connect")
	}
	// Simulate changing settings after the candidate has started dialing.
	root.SetViewOnly(true)
	root.SendStreamPrefs("eco", 60)
	if err := direct.WriteVideoFrame(idr, hevc); err != nil {
		trial.quicMu.Unlock()
		t.Fatal(err)
	}
	if err := direct.WriteVideoFrame(delta, hevc); err != nil {
		trial.quicMu.Unlock()
		t.Fatal(err)
	}
	for trial.frameCounter.Load() < 2 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	if trial.frameCounter.Load() < 2 || root.routed() != root {
		trial.quicMu.Unlock()
		t.Fatal("candidate reader did not drain the IDR and delta while the relay was still active")
	}
	go root.cb.OnVideoFrame([]byte{0x25}, "H.264")
	func() {
		defer trial.quicMu.Unlock()
		expectFrame(0x25)
	}()
	expectFrame(0x22)
	expectFrame(0x24)
	root.handover.mu.Lock()
	baseline := root.handover.delay.relayMS
	root.handover.mu.Unlock()
	if baseline < 0 {
		t.Fatal("missing live relay RTT at promotion")
	}
	if !root.routed().privacyMode.Load() {
		t.Fatal("promotion lost the host blackout state")
	}
	if got := root.MetricsData(0, 0); !root.ViewOnly() || got.Quality != "eco" || got.FPSCap != 60 || got.MediaBytes < uint64(len(idr)+1) {
		t.Fatalf("promotion lost preferences or media history: %+v", got)
	}
	root.SendStreamPrefs("balanced", 30)
	select {
	case <-promoted:
	case <-ctx.Done():
		t.Fatal("host did not receive candidate promotion")
	}
	root.VideoPresented()
	if retire {
		// Advance the six-second observation timer, then drop the promoted
		// connection. The new relay must start without the failed-dial delay.
		m := root.handover
		m.mu.Lock()
		if m.warm == nil {
			m.mu.Unlock()
			t.Fatal("relay was not retained for observation")
		}
		m.warm.Reset(time.Millisecond)
		m.mu.Unlock()
		select {
		case end := <-retired:
			if end.SessionID != trial.candidateFor || end.SuccessorSessionID != trial.attempt.Load().id {
				t.Fatal("relay retirement named the wrong successor")
			}
		case <-ctx.Done():
			t.Fatal("missing relay retirement")
		}
		direct.Close()
		select {
		case got := <-frames:
			if got != 0x21 || root.routed() != root || root.attempt.Load().id == trial.candidateFor {
				t.Fatalf("did not open a fresh relay after direct drop: %x", got)
			}
		case <-time.After(1500 * time.Millisecond):
			t.Fatal("unexpected reconnect backoff after retiring a live relay")
		}
		root.VideoPresented()
		root.SetViewOnly(false)
		root.SendKey(0x41, true)
		root.SendKey(0x41, false)
		root.SendMouseButton(0, true, 0.5, 0.5)
		root.SendMouseButton(0, false, 0.5, 0.5)
		wsSession := root.attempt.Load().id
		for _, want := range []relayInput{
			{Session: wsSession, Kind: "key", Key: 0x41, KeyDown: true},
			{Session: wsSession, Kind: "key", Key: 0x41},
			{Session: wsSession, Kind: "mb", BtnDown: true},
			{Session: wsSession, Kind: "mb"},
		} {
			select {
			case got := <-inputs:
				if got != want {
					t.Fatalf("replacement relay input = %+v, want %+v", got, want)
				}
			case <-ctx.Done():
				t.Fatalf("replacement relay did not receive input %+v", want)
			}
		}
		return
	}
	if stall {
		// Deliver a fresh frame over the live QUIC socket but withhold its
		// presentation acknowledgement. The relay must resume without a hangup.
		if err := direct.WriteVideoFrame(delta, hevc); err != nil {
			t.Fatal(err)
		}
		expectFrame(0x24)
		root.watchVideo(time.Now().Add(nativeWarmStall))
	} else {
		direct.Close()
	}
	for _, want := range []bool{true, false} {
		select {
		case got := <-standby:
			if got != want {
				t.Fatalf("relay standby %v, want %v", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("relay never received standby=%v", want)
		}
	}
	expectFrame(0x23)
	if !root.routed().privacyMode.Load() {
		t.Fatal("return to the warm relay lost the host blackout state")
	}
	if got := root.MetricsData(0, 0); !root.ViewOnly() || got.Quality != "balanced" || got.FPSCap != 30 || got.MediaBytes < uint64(len(idr)+2) {
		t.Fatalf("fallback lost preferences or media history: %+v", got)
	}
}

func TestWarmDirectStallUsesFirstUndisplayedPacket(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	root.ctx, root.cancel = context.WithCancel(context.Background())
	defer root.cancel()
	child := NewSession(Config{WaitForPresentation: true}, Callbacks{})
	child.ctx, child.cancel = context.WithCancel(root.ctx)
	defer child.cancel()
	m := root.handover
	m.active.Store(child)
	m.warm = time.NewTimer(time.Hour)
	defer m.warm.Stop()
	w := &child.attempt.Load().watch
	now := time.Now()
	w.show(now.Add(-time.Minute))
	root.watchVideo(now)
	w.packet(now)
	w.packet(now.Add(time.Second))
	if action := w.next(now.Add(time.Second)); action != 1 {
		t.Fatalf("expected an early keyframe request, got %d", action)
	}
	root.watchVideo(now.Add(nativeWarmStall - time.Millisecond))
	if child.ctx.Err() != nil {
		t.Fatal("counted an idle desktop as a decoder stall")
	}
	child.hidden.Store(true)
	root.watchVideo(now.Add(nativeWarmStall))
	if child.ctx.Err() != nil {
		t.Fatal("cancelled a deliberately hidden viewer")
	}
	child.hidden.Store(false)
	w.resume(now.Add(nativeWarmStall))
	root.watchVideo(now.Add(nativeWarmStall + time.Millisecond))
	if child.ctx.Err() != nil {
		t.Fatal("counted a pause toward the stall budget")
	}
	root.watchVideo(now.Add(2 * nativeWarmStall))
	if child.ctx.Err() == nil {
		t.Fatal("stalled direct route did not yield to the warm relay")
	}
}

func TestNativeHandoverRetainsRelayUntilPresentation(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	root.ctx, root.cancel = context.WithCancel(context.Background())
	defer root.cancel()
	child := NewSession(Config{WaitForPresentation: true}, Callbacks{})
	child.ctx, child.cancel = context.WithCancel(root.ctx)
	defer child.cancel()
	m := root.handover
	m.trial, m.done = child, make(chan struct{})
	m.active.Store(child)
	m.render = time.NewTimer(time.Hour)
	t.Cleanup(func() {
		if m.render != nil {
			m.render.Stop()
		}
		if m.warm != nil {
			m.warm.Stop()
		}
	})
	if root.routed() != child || m.warm != nil {
		t.Fatal("relay must remain open while waiting for the candidate decoder")
	}
	if !root.confirmNativeDirect(child) || m.render != nil || m.warm == nil {
		t.Fatal("presentation must start the relay warm-standby observation period")
	}
	firstTimer := m.warm
	if !root.confirmNativeDirect(child) || m.warm != firstTimer {
		t.Fatal("additional presentation callbacks restarted the standby window")
	}
	// Disconnect after entering the last video callback, before the
	// decoder queue reads the active attempt. The frame is still direct.
	m.frameMu.Lock()
	finished := make(chan struct{})
	go func() {
		root.completeNativeDirect(child, nil)
		close(finished)
	}()
	select {
	case <-finished:
		m.frameMu.Unlock()
		t.Fatal("fallback relabeled an in-flight direct frame as relay output")
	case <-time.After(20 * time.Millisecond):
	}
	q := decoder.New[*attempt](1)
	root.enqueueVideo(&q, []byte{0, 0, 1, 0x26, 1}, "H.265", false)
	m.frameMu.Unlock()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("relay did not resume after the direct callback returned")
	}
	if (<-q.Frames()).Owner != child.attempt.Load() {
		t.Fatal("the last direct frame crossed into the fallback decoder")
	}
	if root.routed() != root || m.warm != nil {
		t.Fatal("candidate closure must restore the relay route")
	}
}

func TestNativeHandoverCancelsCandidateWhenPromoteCannotSend(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	root.ctx, root.cancel = context.WithCancel(context.Background())
	defer root.cancel()
	root.connected.Store(true)
	root.gotFirstFrame.Store(true)
	root.mainDisplay.Store(true)
	root.transportMode = "ws-relay"
	conn := stallRelay(t, root)
	close(conn.resume)

	child := NewSession(Config{}, Callbacks{})
	child.ctx, child.cancel = context.WithCancel(root.ctx)
	defer child.cancel()
	child.transportMode = "quic" // No control stream, so stream.promote cannot send.
	root.handover.trial = child
	root.handover.profile = root.relayProfile()
	root.promoteNativeDirect(root.attempt.Load(), child)

	if child.ctx.Err() == nil || root.routed() != root {
		t.Fatal("failed promotion must cancel the candidate and keep the relay active")
	}
	root.relayWS.Stop()
	awaitRelaySignal(t, root.relayWS.Done())
	if len(conn.packets) != 2 {
		t.Fatalf("expected two standby packets, got %d", len(conn.packets))
	}
	for i, want := range []bool{true, false} {
		packet := conn.packets[i]
		var got struct {
			Type    string `json:"type"`
			Standby bool   `json:"standby"`
		}
		if err := json.Unmarshal(packet[1:], &got); err != nil || got.Type != "stream.standby" || got.Standby != want {
			t.Fatalf("expected relay standby=%t, got %s", want, packet[1:])
		}
	}
}

func TestNativeHandoverDefersDuringInputAndFileTransfer(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.connected.Store(true)
	s.gotFirstFrame.Store(true)
	s.mainDisplay.Store(true)
	if !s.nativeHandoverIdle() {
		t.Fatal("idle primary display should be eligible for handover")
	}
	s.privacyPending.Store(&privacyRequest{id: "pending", on: true})
	if s.nativeCanProbe() {
		t.Fatal("a pending privacy request needs the current control channel")
	}
	s.receivePrivacyState("pending", true, true)
	if !s.nativeHandoverIdle() {
		t.Fatal("host-wide blackout must not pin the desktop to the relay")
	}
	s.SendMouseRel(2, 1)
	if !s.nativeHandoverIdle() {
		t.Fatal("recent pointer movement alone must not prevent handover")
	}
	s.inputGamepads = 1
	if !s.nativeCanProbe() || s.nativeHandoverIdle() {
		t.Fatal("held input should block handover on an eligible transport")
	}
	s.inputGamepads = 0
	s.upload.Store(&fileUpload{})
	if s.nativeHandoverIdle() {
		t.Fatal("handover would interrupt an active file transfer")
	}
}

func TestStreamPrefsWSHEVC(t *testing.T) {
	upgrader := websocket.Upgrader{}
	got := make(chan map[string]any, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if len(data) < 2 || data[0] != 3 {
				continue
			}
			var pkt map[string]any
			if json.Unmarshal(data[1:], &pkt) == nil && pkt["type"] == "stream.prefs" {
				got <- pkt
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + srv.URL[len("http"):]
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	s := NewSession(Config{Quality: "balanced", FPSCap: 60}, Callbacks{})
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer s.cancel()
	s.connected.Store(true)
	s.transportMode = "ws-relay"
	s.relayWS = relayqueue.New(conn, &s.inputSent)
	defer s.closeRelay()

	readPrefs := func() map[string]any {
		t.Helper()
		select {
		case p := <-got:
			return p
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for stream.prefs")
			return nil
		}
	}

	s.applyStreamPrefs("balanced", 60, true)
	p := readPrefs()
	if p["ws_hevc"] != true {
		t.Fatalf("expected ws_hevc=true for auto codec without chroma444, got %#v", p["ws_hevc"])
	}

	s.chroma444.Store(true)
	s.applyStreamPrefs("balanced", 60, true)
	p = readPrefs()
	if p["ws_hevc"] != false {
		t.Fatalf("expected ws_hevc=false when chroma444 is enabled, got %#v", p["ws_hevc"])
	}

	s.chroma444.Store(false)
	s.PreferH264()
	p = readPrefs()
	if p["ws_hevc"] != false || p["codec"] != "h264" {
		t.Fatalf("expected ws_hevc=false and codec=h264 after PreferH264, got %#v", p)
	}
	s.cfg.VideoLimitKbps = 1500
	s.SendStreamPrefs("original", 30)
	p = readPrefs()
	if p["video_limit_kbps"] != float64(1500) || p["bitrate_kbps"] != float64(1500) || p["fps_cap"] != float64(30) {
		t.Fatalf("missing relay rate limit: %#v", p)
	}
}
