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
	hostAccepted := make(chan *HostConn, 1)
	go func() {
		hc, err := AcceptHost(
			ctx, ln, "secret-token",
			func(b []byte) { hostCtrlCh <- b },
			func(b []byte) { hostInputCh <- b },
			nil,
		)
		if err == nil {
			hostAccepted <- hc
		}
	}()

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
		func(b []byte) { clientCtrlCh <- b },
		nil,
	)
	if err != nil {
		t.Fatalf("DialHappyEyeballs: %v", err)
	}
	defer cc.Close()

	hc := <-hostAccepted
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
}
