package portforward

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestUDPFramingAndIdle(t *testing.T) {
	var wire bytes.Buffer
	for _, packet := range [][]byte{nil, {1, 2}, make([]byte, maxUDPDatagram)} {
		if err := writeDatagram(&wire, packet); err != nil {
			t.Fatal(err)
		}
	}
	for _, size := range []int{0, 2, maxUDPDatagram} {
		packet, err := readDatagram(&wire)
		if err != nil || len(packet) != size {
			t.Fatalf("want packet length %d, got %d (%v)", size, len(packet), err)
		}
	}
	if err := writeDatagram(&wire, make([]byte, maxUDPDatagram+1)); !errors.Is(err, ErrProtocol) || wire.Len() != 0 {
		t.Fatalf("oversized packet reached the wire: %v", err)
	}
	wire.Write(binary.BigEndian.AppendUint16(nil, maxUDPDatagram+1))
	if _, err := readDatagram(&wire); !errors.Is(err, ErrProtocol) {
		t.Fatalf("oversized packet length accepted: %v", err)
	}

	var activity udpActivity
	activity.last.Store(int64(time.Since(udpClock) - udpIdleTimeout))
	if !activity.expired() {
		t.Fatal("idle flow did not expire")
	}
	activity.touch()
	if activity.expired() {
		t.Fatal("activity did not refresh the flow")
	}
}

func TestMuxUDPQueueDoesNotBlockTCP(t *testing.T) {
	mux := newMux(&testMuxWire{}, nil)
	defer mux.Close()
	udp := mux.add(1, true)
	tcp := mux.add(2, false)
	if !udp.receive(muxResult, encodeResult(nil)) {
		t.Fatal("failed to open UDP flow")
	}
	for i := range udpQueueSize + 1 {
		if !udp.receive(muxDatagram, []byte{byte(i)}) {
			t.Fatal("UDP queue saturation interrupted the mux")
		}
	}
	if !tcp.receive(muxData, []byte("tcp")) {
		t.Fatal("UDP queue saturation prevented TCP delivery")
	}
	var data [3]byte
	if n, err := tcp.Read(data[:]); n != len(data) || err != nil || string(data[:]) != "tcp" {
		t.Fatalf("TCP stream: %q, %v", data, err)
	}
	if len(udp.packets) != udpQueueSize {
		t.Fatalf("UDP queue has %d queued packets", len(udp.packets))
	}
	for i := range udpQueueSize {
		packet, err := udp.receiveDatagram()
		if err != nil || !bytes.Equal(packet, []byte{byte(i)}) {
			t.Fatalf("UDP packet %d: %v, %v", i, packet, err)
		}
	}
	if !udp.receive(muxClose, encodeResult(ErrRefused)) {
		t.Fatal("rejected UDP terminal error")
	}
	if _, err := udp.receiveDatagram(); !errors.Is(err, ErrRefused) {
		t.Fatalf("UDP terminal error: %v", err)
	}
}

func TestUDPHostPinsTargetAndSharesConnectionQuota(t *testing.T) {
	ctx := context.Background()
	policy, err := Compile(Settings{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(policy)
	host.resolver = fixedResolver{netip.MustParseAddr("192.168.1.10"), netip.MustParseAddr("127.0.0.1")}
	host.dial = func(_ context.Context, network, address string) (net.Conn, error) {
		if !ValidProtocol(network) || address != "127.0.0.1:8080" {
			t.Fatalf("dialed an unvalidated destination: %s %s", network, address)
		}
		first, second := net.Pipe()
		t.Cleanup(func() { _ = second.Close() })
		return first, nil
	}
	session, err := host.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for range maxRuleConnections {
		if _, err := session.OpenUDP(ctx, "udp", "target.example", 8080); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := session.OpenUDP(ctx, "udp", "target.example", 8080); !errors.Is(err, ErrLimit) {
		t.Fatalf("UDP rule exceeded its quota: %v", err)
	}
	for _, rule := range []string{"tcp-a", "tcp-b", "tcp-c"} {
		for range maxRuleConnections {
			if _, err := session.Open(ctx, rule, "target.example", 8080); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := session.OpenUDP(ctx, "udp-b", "target.example", 8080); !errors.Is(err, ErrLimit) {
		t.Fatalf("UDP bypassed the shared device quota: %v", err)
	}
}

func TestForwardHandshakeRequiresCurrentVersion(t *testing.T) {
	wire := &testMuxWire{incoming: [][]byte{muxFrame(muxReady, 0, encodeResult(nil))}}
	if _, err := ConnectMux(context.Background(), wire); !errors.Is(err, ErrProtocol) {
		t.Fatalf("accepted unversioned handshake: %v", err)
	}
}

func TestRunningTemplateRestartsOnProtocolChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	rule := Rule{Protocol: ProtocolUDP, ID: "template", Device: "host", TargetHost: "127.0.0.1", TargetPort: 5353}
	port, err := rule.randomPort()
	if err != nil {
		t.Fatal(err)
	}
	rule.Protocol = ProtocolTCP
	rule.LocalPort = port
	dialed := make(chan string, 2)
	c := NewController(nil, func(_ context.Context, rule Rule) (Transport, error) {
		dialed <- rule.Protocol
		return &controllerTestTransport{done: make(chan struct{})}, nil
	}, nil)
	defer c.Close("test")
	if err := c.ReconcileTemplates(1, []Rule{rule}); err != nil {
		t.Fatal(err)
	}
	if err := c.Enable(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	if got := <-dialed; got != ProtocolTCP {
		t.Fatalf("first dial used %q", got)
	}
	rule.Protocol = ProtocolUDP
	if err := c.ReconcileTemplates(2, []Rule{rule}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-dialed:
		if got != ProtocolUDP {
			t.Fatalf("restart used %q", got)
		}
	case <-ctx.Done():
		t.Fatal("protocol change did not restart the rule")
	}
	tcp, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)})
	if err != nil {
		t.Fatalf("protocol change left the TCP port occupied: %v", err)
	}
	defer tcp.Close()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		status := c.Status()[0]
		if status.Listening {
			break
		}
		if status.Error != "" {
			t.Fatalf("UDP restart failed: %+v", status)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("UDP listener did not start: %+v", status)
		}
	}

	conflict := rule
	conflict.ID = "wildcard"
	conflict.ListenAllIPv4 = true
	if err := c.ReconcileTemplates(3, []Rule{rule, conflict}); err != nil {
		t.Fatal(err)
	}
	if err := c.Enable(ctx, conflict.ID); !errors.Is(err, ErrPortInUse) {
		t.Fatalf("same-protocol bind conflict: %v", err)
	}
}
