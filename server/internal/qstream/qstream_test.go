package qstream

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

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
		func(frame []byte, codec string) {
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
