package qstream

import (
	"bytes"
	"context"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/stun/v3"
	"github.com/quic-go/quic-go"
)

func TestQUICEndpointSelection(t *testing.T) {
	allowed := []string{"192.168.1.20:45000", "100.70.3.2:4000", "[fd12::1]:9900", "[2001:db8::1]:3478"}
	all := append(slices.Clone(allowed), "198.18.0.1:3478", "[::ffff:198.19.1.2]:123",
		"192.168.1.20:45000", "[::ffff:192.168.1.20]:45000", "[fe80::21]:45000",
		"[::]:443", "0.0.0.0:3111", "224.0.0.1:9999", "192.168.1.20:0", "invalid")
	if got := dialEndpoints(all); !slices.Equal(got, allowed) {
		t.Fatalf("dial candidates = %v, want %v", got, allowed)
	}
	for _, test := range []struct{ address, want string }{
		{"192.0.2.1", "192.0.2.1:3478"},
		{"[2001:db8::2]:9999", "[2001:db8::2]:9999"},
		{"198.18.1.1:3478", ""},
		{"[::ffff:198.19.1.1]:3478", ""},
	} {
		var got string
		if target := stunTarget(context.Background(), test.address); target != nil {
			got = target.String()
		}
		if got != test.want {
			t.Fatalf("target for %s = %q, want %q", test.address, got, test.want)
		}
	}
}

func TestDiscoverSTUNEndpointUsesAndClearsDeadline(t *testing.T) {
	listen := func() *net.UDPConn {
		t.Helper()
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	client, silent := listen(), listen()
	if got := discoverSTUNEndpoint(client, []string{silent.LocalAddr().String()}, time.Now().Add(30*time.Millisecond)); got != "" {
		t.Fatalf("unexpected mapping from silent server: %s", got)
	}

	// A subsequent write on the same socket must work after the probe times out.
	if _, err := client.WriteToUDP([]byte("ready"), silent.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatalf("probe left an expired write deadline: %v", err)
	}

	responder := listen()
	_ = responder.SetReadDeadline(time.Now().Add(2 * time.Second))
	go func() {
		buf := make([]byte, 1500)
		n, from, err := responder.ReadFromUDP(buf)
		if err != nil {
			return
		}
		request := &stun.Message{Raw: buf[:n]}
		if request.Decode() != nil {
			return
		}
		// A proxy mapping must not win the race against a real address.
		bad := stun.MustBuild(stun.NewTransactionIDSetter(request.TransactionID), stun.BindingSuccess,
			&stun.XORMappedAddress{IP: net.IPv4(198, 18, 0, 1), Port: from.Port})
		_, _ = responder.WriteToUDP(bad.Raw, from)
		reply := stun.MustBuild(stun.NewTransactionIDSetter(request.TransactionID), stun.BindingSuccess,
			&stun.XORMappedAddress{IP: from.IP, Port: from.Port})
		_, _ = responder.WriteToUDP(reply.Raw, from)
	}()
	addresses := []string{silent.LocalAddr().String(), responder.LocalAddr().String()}
	if got, want := discoverSTUNEndpoint(client, addresses, time.Now().Add(time.Second)), client.LocalAddr().String(); got != want {
		t.Fatalf("STUN mapping = %q, want %q", got, want)
	}
}

// Exercise the host's wildcard UDP listener and advertised interface addresses.
// Stay on this machine and never contact a remote peer or a STUN service.
func TestQUICLocalInterfaceRoundTrip(t *testing.T) {
	udp, err := net.ListenUDP("udp", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	endpoints := DiscoverEndpoints(udp, nil)
	if !slices.Equal(dialEndpoints(endpoints), endpoints) {
		t.Fatal("host advertised invalid, duplicate or proxy endpoints")
	}
	lan := make([]string, 0, len(endpoints))
	for _, ep := range endpoints {
		host, _, _ := net.SplitHostPort(ep)
		if ip := net.ParseIP(host); ip.To4() != nil && ip.IsPrivate() {
			lan = append(lan, ep)
		}
	}
	if len(lan) == 0 {
		t.Skip("no private IPv4 interface")
	}
	cert, fingerprint, err := GeneratePinnedCert()
	if err != nil {
		t.Fatal(err)
	}
	tr := &quic.Transport{Conn: udp}
	defer tr.Close()
	listener, err := tr.Listen(ServerTLSConfig(cert), QUICConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	control, reply := make(chan string, 1), make(chan string, 1)
	video := make(chan string, 1)
	accepted := make(chan *HostConn, 1)
	go func() {
		host, _ := AcceptHost(ctx, listener, "test", func(b []byte) { control <- string(b) }, nil, nil)
		accepted <- host
	}()
	start := time.Now()
	client, err := DialHappyEyeballs(ctx, lan, fingerprint, "test",
		func(frame []byte, codec string, _ bool) { video <- codec + ":" + string(frame) },
		nil, func(b []byte) { reply <- string(b) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	host := <-accepted
	if host == nil {
		t.Fatal("local QUIC handshake failed")
	}
	defer host.Close()
	if err := client.SendCtrl([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if !host.SendCtrl([]byte("pong")) {
		t.Fatal("failed to queue control reply")
	}
	if err := host.WriteVideoFrameCodec([]byte("test"), CodecH264, true); err != nil {
		t.Fatal(err)
	}
	for ch, want := range map[chan string]string{control: "ping", reply: "pong", video: "H.264:test"} {
		select {
		case got := <-ch:
			if got != want {
				t.Fatalf("payload %q, want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("timeout waiting for %s", want)
		}
	}
	t.Logf("private IPv4 candidates=%d, handshake and bidirectional data took %s", len(lan), time.Since(start))
}

func TestAcceptAuthenticatedWithStalledCandidate(t *testing.T) {
	cert, fingerprint, err := GeneratePinnedCert()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := quic.ListenAddr("127.0.0.1:0", ServerTLSConfig(cert), QUICConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addr := listener.Addr().String()
	stalled, err := quic.DialAddr(ctx, addr, ClientTLSConfig(fingerprint), QUICConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.CloseWithError(0, "")

	const token = "test-token"
	accepted := make(chan quic.Connection, 1)
	go func() {
		conn, _, _ := AcceptAuthenticated(ctx, listener, token)
		accepted <- conn
	}()
	conn, _, err := DialAuthenticated(ctx, []string{addr}, fingerprint, token)
	if err != nil {
		t.Fatalf("a stalled candidate blocked authentication: %v", err)
	}
	defer conn.CloseWithError(0, "")
	host := <-accepted
	if host == nil {
		t.Fatal("host did not accept the authenticated connection")
	}
	defer host.CloseWithError(0, "")
}

func roundTripListener(t *testing.T) (context.Context, *quic.Listener, string, string) {
	t.Helper()
	cert, certHash, err := GeneratePinnedCert()
	if err != nil {
		t.Fatalf("GeneratePinnedCert: %v", err)
	}
	udpConn, err := ListenUDP()
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	t.Cleanup(func() { udpConn.Close() })

	tr := &quic.Transport{Conn: udpConn}
	t.Cleanup(func() { tr.Close() })

	ln, err := tr.Listen(ServerTLSConfig(cert), QUICConfig())
	if err != nil {
		t.Fatalf("tr.Listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)

	addr := (&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: udpConn.LocalAddr().(*net.UDPAddr).Port}).String()
	return ctx, ln, addr, certHash
}

func awaitHost(t *testing.T, ctx context.Context, accepted <-chan *HostConn) *HostConn {
	t.Helper()
	select {
	case hc := <-accepted:
		return hc
	case <-ctx.Done():
		t.Fatal("timeout waiting for QUIC host")
		return nil
	}
}

func TestQUICHostViewerRoundTrip(t *testing.T) {
	ctx, ln, addr, certHash := roundTripListener(t)

	hostCtrlCh := make(chan []byte, 8)
	hostInputCh := make(chan []byte, 8)
	registered := make(chan *HostConn, 1)
	closed := make(chan struct{})
	hostAccepted := make(chan *HostConn, 1)
	go func() {
		hc, err := AcceptHost(
			ctx, ln, "secret-token",
			func(b []byte) { hostCtrlCh <- b },
			func(b []byte) { hostInputCh <- b },
			func() { (<-registered).Close(); close(closed) },
		)
		if err == nil {
			hostAccepted <- hc
		}
	}()

	audioCh := make(chan []byte, 2)
	videoCh := make(chan []byte, 8)
	clientCtrlCh := make(chan []byte, 8)
	cc, err := DialHappyEyeballs(
		ctx,
		[]string{"127.0.0.1:1", addr},
		certHash,
		"secret-token",
		func(frame []byte, codec string, hdr10 bool) {
			if hdr10 {
				codec += "-HDR10"
			}
			videoCh <- append([]byte(codec+":"), frame...)
		},
		func(_ uint16, b []byte) { audioCh <- b },
		func(b []byte) { clientCtrlCh <- b },
		nil,
	)
	if err != nil {
		t.Fatalf("DialHappyEyeballs: %v", err)
	}
	defer cc.Close()

	hc := awaitHost(t, ctx, hostAccepted)
	registered <- hc
	defer hc.Close()

	// 1. Video IDR + P-frame + second IDR (new stream preempting old stream)
	idr1 := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0xAA, 0xBB}
	p1 := []byte{0x00, 0x00, 0x00, 0x01, 0x61, 0xCC}
	idr2 := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0xDD}
	if err := hc.WriteVideoFrame(idr1, false); err != nil {
		t.Fatalf("WriteVideoFrame idr1: %v", err)
	}
	if got := <-videoCh; !bytes.Equal(got, append([]byte("H.264:"), idr1...)) {
		t.Fatalf("unexpected idr1: %x", got)
	}
	if err := hc.WriteVideoFrame(p1, false); err != nil {
		t.Fatalf("WriteVideoFrame p1: %v", err)
	}
	if got := <-videoCh; !bytes.Equal(got, append([]byte("H.264:"), p1...)) {
		t.Fatalf("unexpected p1: %x", got)
	}
	if err := hc.WriteVideoFrame(idr2, false); err != nil {
		t.Fatalf("WriteVideoFrame idr2: %v", err)
	}
	if got := <-videoCh; !bytes.Equal(got, append([]byte("H.264:"), idr2...)) {
		t.Fatalf("unexpected idr2: %x", got)
	}

	for _, tc := range []struct {
		flags byte
		label string
	}{
		{CodecH265 | CodecFlagHDR10, "H.265-HDR10:"},
		{CodecAV1, "AV1:"},
		{CodecAV1 | CodecFlagHDR10, "AV1:"},
		{CodecH265, "H.265:"},
	} {
		if err := hc.WriteVideoFrameCodec(idr2, tc.flags, true); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-videoCh:
			if !bytes.Equal(got, append([]byte(tc.label), idr2...)) {
				t.Fatalf("flags %x: %x", tc.flags, got)
			}
		case <-ctx.Done():
			t.Fatalf("lost frame with flags %x", tc.flags)
		}
	}
	if err := hc.WriteAudio([]byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	select {
	case pkt := <-audioCh:
		if !bytes.Equal(pkt, []byte{1, 2, 3}) {
			t.Fatal(pkt)
		}
	case <-ctx.Done():
		t.Fatal("audio timeout")
	}
	// 2. Bidirectional control JSON
	hc.SendCtrl([]byte(`{"type":"cursor.shape","shape":"pointer"}`))
	if got := string(<-clientCtrlCh); got != `{"type":"cursor.shape","shape":"pointer"}` {
		t.Fatalf("unexpected client ctrl: %s", got)
	}
	if err := cc.SendCtrl([]byte(`{"type":"mb","btn":0,"dn":true}`)); err != nil {
		t.Fatalf("SendCtrl: %v", err)
	}
	if got := string(<-hostCtrlCh); got != `{"type":"mb","btn":0,"dn":true}` {
		t.Fatalf("unexpected host ctrl: %s", got)
	}

	// 3. QUIC Datagram mouse move
	if err := cc.SendInput([]byte(`{"t":"ma","x":0.5,"y":0.25}`)); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	if got := string(<-hostInputCh); got != `{"t":"ma","x":0.5,"y":0.25}` {
		t.Fatalf("unexpected host input: %s", got)
	}
	cc.Close()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("remote close callback deadlocked reentering Close")
	}

}

func TestAudioFragments(t *testing.T) {
	var a audioAssembler
	first := append([]byte{opusFirst, 0, 1, 0, 8}, bytes.Repeat([]byte{1}, 637)...)
	last := append([]byte{opusLast, 0, 1, 0, 8}, bytes.Repeat([]byte{2}, 638)...)
	if _, pkt := a.accept(last); pkt != nil {
		t.Fatal("premature delivery")
	}
	if _, pkt := a.accept([]byte{opusFirst, 0, 1, 0, 9, 1}); pkt != nil {
		t.Fatal("mixed fragments")
	}
	seq, pkt := a.accept(first)
	if seq != 8 || len(pkt) != 1275 || pkt[636] != 1 || pkt[637] != 2 {
		t.Fatal(seq, len(pkt))
	}
}

func TestAudioFECSinglePacketLoss(t *testing.T) {
	var a audioAssembler
	frameA := []byte{0x11, 0x22, 0x33, 0x44, 0x55}
	frameB := []byte{0xAA, 0xBB, 0xCC}
	// Build XOR parity for baseSeq=10 (covers seq=10 and seq=11).
	xor := make([]byte, len(frameA))
	copy(xor, frameA)
	for i := range frameB {
		xor[i] ^= frameB[i]
	}
	fecPkt := []byte{MsgOpusFEC, 0, 0, 0, 10, 0, byte(len(frameA)), 0, byte(len(frameB))}
	fecPkt = append(fecPkt, xor...)

	// Case 1: seq=10 arrived, seq=11 dropped -> FEC recovers seq=11.
	pktA := append([]byte{MsgOpus, 0, 0, 0, 10}, frameA...)
	if s, got := a.accept(pktA); s != 10 || !bytes.Equal(got, frameA) {
		t.Fatalf("unexpected frameA: seq=%d got=%x", s, got)
	}
	if s, got := a.accept(fecPkt); s != 11 || !bytes.Equal(got, frameB) {
		t.Fatalf("expected FEC recovery of seq=11: seq=%d got=%x", s, got)
	}

	// Case 2: seq=12 dropped, seq=13 arrived -> FEC recovers seq=12.
	var b audioAssembler
	fecPkt2 := []byte{MsgOpusFEC, 0, 0, 0, 12, 0, byte(len(frameA)), 0, byte(len(frameB))}
	fecPkt2 = append(fecPkt2, xor...)
	pktB := append([]byte{MsgOpus, 0, 0, 0, 13}, frameB...)
	if s, got := b.accept(pktB); s != 13 || !bytes.Equal(got, frameB) {
		t.Fatalf("unexpected frameB: seq=%d got=%x", s, got)
	}
	if s, got := b.accept(fecPkt2); s != 12 || !bytes.Equal(got, frameA) {
		t.Fatalf("expected FEC recovery of seq=12: seq=%d got=%x", s, got)
	}
}

func TestVideoFrameBounds(t *testing.T) {
	var buf bytes.Buffer
	large := make([]byte, (8<<20)+1)
	large[len(large)-1] = 99
	if err := WriteFramed(&buf, CodecH264, large); err != nil {
		t.Fatal(err)
	}
	_, got, err := ReadFramed(&buf, MaxVideoFrameSize)
	if err != nil || !bytes.Equal(got, large) {
		t.Fatal("large frame failed", err)
	}
	if _, _, err = ReadFramed(bytes.NewReader([]byte{1, 2, 0, 0, 1}), MaxVideoFrameSize); err == nil {
		t.Fatal("oversized header accepted")
	}
}

func TestCancelBlockedAuth(t *testing.T) {
	cert, hash, err := GeneratePinnedCert()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := quic.ListenAddr("127.0.0.1:0", ServerTLSConfig(cert), QUICConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	go func() {
		c, err := ln.Accept(ctx)
		if err != nil {
			return
		}
		stream, err := c.AcceptStream(ctx)
		if err != nil {
			return
		}
		if _, _, err := ReadFramed(stream, 4096); err != nil {
			return
		}
		close(started)
		<-c.Context().Done()
	}()
	result := make(chan error, 1)
	go func() {
		_, err := DialHappyEyeballs(ctx, []string{ln.Addr().String()}, hash, "token", nil, nil, nil, nil)
		result <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("auth never started")
	}
	cancel()
	select {
	case err := <-result:
		if err != context.Canceled {
			t.Fatalf("auth result %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("auth read blocked after cancel")
	}
}

func TestReliableControlWaitsForQueueSpace(t *testing.T) {
	host := &HostConn{ctx: context.Background(), ctrlCh: make(chan []byte, 1)}
	if !host.SendCtrl([]byte("first")) || host.SendCtrl([]byte("best effort")) {
		t.Fatal("best-effort control did not report queue overflow")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	sent := make(chan bool, 1)
	go func() { sent <- host.SendCtrlReliable(ctx, []byte("second")) }()
	if first := <-host.ctrlCh; string(first) != "first" {
		t.Fatalf("first packet = %q", first)
	}
	if !<-sent {
		t.Fatal("reliable control was dropped")
	}
	if second := <-host.ctrlCh; string(second) != "second" {
		t.Fatalf("second packet = %q", second)
	}
}

func TestQUICPerFrameStreamRoundTrip(t *testing.T) {
	ctx, ln, addr, certHash := roundTripListener(t)

	hostAccepted := make(chan *HostConn, 1)
	go func() {
		hc, err := AcceptHost(ctx, ln, "per-frame-token", nil, nil, nil)
		if err == nil {
			hostAccepted <- hc
		}
	}()

	videoCh := make(chan []byte, 16)
	cc, err := DialHappyEyeballsWithOptions(
		ctx,
		[]string{addr},
		certHash,
		"per-frame-token",
		ClientOptions{PerFrameStream: true},
		func(frame []byte, _ string, _ bool) {
			videoCh <- append([]byte(nil), frame...)
		},
		nil,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("DialHappyEyeballsWithOptions: %v", err)
	}
	defer cc.Close()

	hc := awaitHost(t, ctx, hostAccepted)
	defer hc.Close()
	hc.SetPerFrameStream(true)

	frames := [][]byte{
		{0x00, 0x00, 0x00, 0x01, 0x65, 0x01, 0xAA}, // IDR
		{0x00, 0x00, 0x00, 0x01, 0x41, 0x02, 0xBB}, // P1
		{0x00, 0x00, 0x00, 0x01, 0x41, 0x03, 0xCC}, // P2
		{0x00, 0x00, 0x00, 0x01, 0x41, 0x04, 0xDD}, // P3
		{0x00, 0x00, 0x00, 0x01, 0x41, 0x05, 0xEE}, // P4
		{0x00, 0x00, 0x00, 0x01, 0x41, 0x06, 0xFF}, // P5
	}
	// Send all frames back-to-back without waiting so multiple per-frame
	// uni-streams are in flight concurrently.
	for i, f := range frames {
		if err := hc.WriteVideoFrame(f, false); err != nil {
			t.Fatalf("WriteVideoFrame[%d]: %v", i, err)
		}
		hc.streamMu.Lock()
		stillOpen := hc.curStream != nil
		hc.streamMu.Unlock()
		if stillOpen {
			t.Fatalf("frame %d left curStream open in per-frame mode", i)
		}
	}

	for i, want := range frames {
		select {
		case got := <-videoCh:
			if !bytes.Equal(got, want) {
				t.Fatalf("frame %d delivered out of order: got %x, want %x", i, got, want)
			}
		case <-ctx.Done():
			t.Fatalf("timeout waiting for frame %d/%d", i+1, len(frames))
		}
	}
}

func testFrame(seq uint64, key bool) reorderedFrame {
	return reorderedFrame{id: 3 + seq*perFrameStreamStep, key: key}
}

func reorderScenario(t *testing.T) (push func(int, uint64, bool, ...uint64), poll func(int, bool)) {
	t.Helper()
	var q frameReorderQueue
	t.Cleanup(q.close)
	start := time.Unix(1000, 0)
	at := func(ms int) time.Time { return start.Add(time.Duration(ms) * time.Millisecond) }
	push = func(ms int, seq uint64, key bool, want ...uint64) {
		t.Helper()
		frames, expired := q.push(testFrame(seq, key), at(ms), nil, nil)
		if expired || len(frames) != len(want) || len(q.pending) > perFrameMaxReorder {
			t.Fatalf("after frame %d: delivered %v, want sequences %v, expired=%v pending=%d", seq, frames, want, expired, len(q.pending))
		}
		for i, n := range want {
			if frames[i].id != testFrame(n, false).id {
				t.Fatalf("after frame %d: delivered %v, want sequences %v", seq, frames, want)
			}
		}
	}
	poll = func(ms int, want bool) {
		t.Helper()
		var cancelled uint64
		got := q.flushExpired(at(ms), func(id uint64) { cancelled = id })
		if got != want || (cancelled != 0) != want {
			t.Fatalf("at %dms: expired=%v, cancel before %d, want expiration=%v", ms, got, cancelled, want)
		}
	}
	return push, poll
}

func TestFrameReorderQueueOutOfOrderPreemptionAndTimeout(t *testing.T) {
	push, poll := reorderScenario(t)
	push(0, 5, false)
	push(1, 2, false)
	push(2, 1, false)
	push(3, 0, true, 0, 1, 2)
	push(4, 4, false)
	push(5, 3, false, 3, 4, 5)
	push(10, 7, false) // missing 6
	poll(30, false)
	poll(60, true)
	push(65, 8, false)
	push(66, 10, false)
	push(70, 9, true, 9, 10) // discard 8, keep 10
	push(71, 12, false)
	push(72, 11, false, 11, 12)
}

func TestFrameReorderQueueRecoveryDeltaBeforeIDR(t *testing.T) {
	push, poll := reorderScenario(t)
	push(0, 0, true, 0)
	push(1, 2, false)
	poll(50, true)
	push(55, 4, false)
	push(60, 3, true, 3, 4)
	push(65, 5, false, 5)
	poll(200, false)
}

func TestFrameReorderQueueKeyframeResetsGapTimer(t *testing.T) {
	push, poll := reorderScenario(t)
	push(0, 0, true, 0)
	push(1, 2, false)
	push(43, 5, false)
	push(44, 3, true, 3) // P4 gets a full 45ms after this IDR.
	poll(47, false)
	poll(88, false)
	push(88, 4, false, 4, 5)
}

func TestFrameReorderQueueBoundedRecovery(t *testing.T) {
	push, poll := reorderScenario(t)
	push(0, 0, true, 0)
	push(1, 2, false)
	poll(50, true)
	for seq := uint64(4); seq <= 68; seq++ {
		push(60, seq, false)
	}
	poll(200, false)
	push(201, 60, true, 60, 61, 62, 63, 64, 65, 66, 67, 68)
}

func TestFrameReorderQueueTimerAndClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var q frameReorderQueue
		var expirations atomic.Int32
		onTimeout := func() {
			if q.flushExpired(time.Now(), nil) {
				expirations.Add(1)
			}
		}
		gap := func(seq uint64) {
			q.push(testFrame(seq, true), time.Now(), nil, onTimeout)
			q.push(testFrame(seq+2, false), time.Now(), nil, onTimeout)
		}
		gap(0)
		time.Sleep(perFrameReorderTimeout - time.Millisecond)
		synctest.Wait()
		if expirations.Load() != 0 {
			t.Fatal("timer fired early")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if expirations.Load() != 1 {
			t.Fatal("missing timer callback")
		}
		gap(3)
		q.close()
		time.Sleep(perFrameReorderTimeout)
		synctest.Wait()
		if expirations.Load() != 1 {
			t.Fatal("closed queue expired again")
		}
	})
}

func TestPerFrameStreamRetentionAndEviction(t *testing.T) {
	cc := &ClientConn{ctx: context.Background(), perFrameStream: true}

	// Open 9 consecutive uni-streams (IDs 3, 7, ..., 35: 8 steps behind latest).
	probes := make([]*videoReceiveProbe, 9)
	for i := range probes {
		probes[i] = &videoReceiveProbe{id: quic.StreamID(3 + i*4)}
		if !cc.activateVideoStream(probes[i]) {
			t.Fatalf("stream %d rejected", probes[i].id)
		}
	}
	for i, p := range probes {
		if p.cancelled {
			t.Fatalf("in-flight stream %d (id=%d) was cancelled prematurely", i, p.id)
		}
	}

	// Opening stream 39 (> 3 + 8*4 = 35) must cancel stream 3 but keep stream 7..35.
	p10 := &videoReceiveProbe{id: 39}
	if !cc.activateVideoStream(p10) {
		t.Fatal("stream 39 rejected")
	}
	if !probes[0].cancelled {
		t.Fatal("stream 3 was not cancelled when >8 streams behind")
	}
	for i := 1; i < len(probes); i++ {
		if probes[i].cancelled {
			t.Fatalf("stream %d (id=%d) cancelled too early", i, probes[i].id)
		}
	}

	// A keyframe on stream 35 cancels all older streams (< 35) but keeps 35 and 39.
	cc.cancelOlderStreams(35)
	for i := 1; i < 8; i++ {
		if !probes[i].cancelled {
			t.Fatalf("stream %d (id=%d) not cancelled by keyframe on 35", i, probes[i].id)
		}
	}
	if probes[8].cancelled || p10.cancelled {
		t.Fatal("keyframe cancelled itself or a newer stream")
	}
}
