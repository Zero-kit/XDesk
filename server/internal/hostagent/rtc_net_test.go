package hostagent

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/pion/transport/v3"
	"github.com/pion/transport/v3/stdnet"
	"github.com/pion/webrtc/v4"
	"sync"
)

func TestCancelInterruptsBlockedICEWrite(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, other := net.Pipe()
	defer conn.Close()
	defer other.Close()
	n := sessionNet{ctx: ctx}
	n.interruptOnCancel(conn)
	result := make(chan error, 1)
	go func() { _, err := conn.Write([]byte{1}); result <- err }()
	select {
	case <-result:
		t.Fatal("write should be blocked")
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not unblock transport")
	}
}

func TestSessionICEDatagramsAreIsolated(t *testing.T) {
	network, err := stdnet.NewNet()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := sessionNet{Net: network, ctx: ctx}
	bctx, stop := context.WithCancel(context.Background())
	defer stop()
	b := sessionNet{Net: network, ctx: bctx}
	local := &net.UDPAddr{IP: net.IPv6loopback}
	c, err := a.ListenUDP("udp6", local)
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	defer c.Close()
	other, err := b.ListenPacket("udp6", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	cancel()
	until := time.Now().Add(time.Second)
	for {
		_, err = c.WriteTo([]byte("test"), other.LocalAddr())
		if errors.Is(err, os.ErrDeadlineExceeded) {
			break
		}
		if err != nil || time.Now().After(until) {
			t.Fatalf("socket remained writable: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := other.WriteTo([]byte("alive"), c.LocalAddr()); err != nil {
		t.Fatal(err)
	}
}

// Force a real Pion ICE candidate check to stall in WriteTo, as can happen
// during an IPv6 path change. The socket is confined to loopback.
type stalledNetwork struct {
	transport.Net
	writing chan struct{}
	once    sync.Once
}

type stalledUDP struct {
	transport.UDPConn
	network *stalledNetwork
	pipe    net.Conn
	reader  net.Conn
}

func (n *stalledNetwork) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	udp, err := n.Net.ListenUDP(network, addr)
	if err != nil {
		return nil, err
	}
	writer, reader := net.Pipe()
	return &stalledUDP{udp, n, writer, reader}, nil
}
func (c *stalledUDP) WriteTo(data []byte, addr net.Addr) (int, error) {
	c.network.once.Do(func() { close(c.network.writing) })
	return c.pipe.Write(data)
}
func (c *stalledUDP) SetWriteDeadline(t time.Time) error { return c.pipe.SetWriteDeadline(t) }
func (c *stalledUDP) Close() error {
	c.pipe.Close()
	c.reader.Close()
	return c.UDPConn.Close()
}

func TestICEHangupDuringBlockedCandidateCheck(t *testing.T) {
	network, err := stdnet.NewNet()
	if err != nil {
		t.Fatal(err)
	}
	stalled := &stalledNetwork{Net: network, writing: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	makePC := func(stall bool) *webrtc.PeerConnection {
		t.Helper()
		var se webrtc.SettingEngine
		se.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
		se.SetIncludeLoopbackCandidate(true)
		se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		if stall {
			se.SetNet(sessionNet{Net: stalled, ctx: ctx})
		}
		pc, e := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{})
		if e != nil {
			t.Fatal(e)
		}
		return pc
	}
	offerer := makePC(false)
	defer offerer.Close()
	if _, err = offerer.CreateDataChannel("test", nil); err != nil {
		t.Fatal(err)
	}
	offer, err := offerer.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(offerer)
	if err = offerer.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gathered:
	case <-time.After(3 * time.Second):
		t.Fatal("loopback gathering timed out")
	}
	answerer := makePC(true)
	if err = answerer.SetRemoteDescription(*offerer.LocalDescription()); err != nil {
		t.Fatal(err)
	}
	answer, err := answerer.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = answerer.SetLocalDescription(answer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stalled.writing:
	case <-time.After(3 * time.Second):
		t.Fatal("no ICE check")
	}
	cancel()
	closed := make(chan struct{})
	go func() { defer close(closed); _ = answerer.Close() }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("ICE shutdown blocked")
	}
}
