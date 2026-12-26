package qstream

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/pion/stun/v3"
	"github.com/quic-go/quic-go"
)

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
		reply := stun.MustBuild(stun.NewTransactionIDSetter(request.TransactionID), stun.BindingSuccess,
			&stun.XORMappedAddress{IP: from.IP, Port: from.Port})
		_, _ = responder.WriteToUDP(reply.Raw, from)
	}()
	addresses := []string{silent.LocalAddr().String(), responder.LocalAddr().String()}
	if got, want := discoverSTUNEndpoint(client, addresses, time.Now().Add(time.Second)), client.LocalAddr().String(); got != want {
		t.Fatalf("STUN mapping = %q, want %q", got, want)
	}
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

func TestQUICHostViewerRoundTrip(t *testing.T) {
	cert, certHash, err := GeneratePinnedCert()
	if err != nil {
		t.Fatalf("GeneratePinnedCert: %v", err)
	}
	udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	defer udpConn.Close()

	tr := &quic.Transport{Conn: udpConn}
	defer tr.Close()

	ln, err := tr.Listen(ServerTLSConfig(cert), QUICConfig())
	if err != nil {
		t.Fatalf("tr.Listen: %v", err)
	}
	defer ln.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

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
	addr := udpConn.LocalAddr().String()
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

	hc := <-hostAccepted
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
