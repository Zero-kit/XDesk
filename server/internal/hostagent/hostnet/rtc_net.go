package hostnet

import (
	"context"
	"net"
	"time"

	"github.com/pion/transport/v3"
)

// Pion closes the ICE task loop before its sockets. A blocked STUN write
// would otherwise keep PeerConnection.Close waiting for that same loop.
// Only interrupt sockets created for the cancelled session.
type sessionNet struct {
	transport.Net
	ctx context.Context
}

func (n sessionNet) interruptOnCancel(c interface{ SetWriteDeadline(time.Time) error }) {
	context.AfterFunc(n.ctx, func() { _ = c.SetWriteDeadline(time.Now()) })
}

func (n sessionNet) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	c, err := n.Net.ListenUDP(network, addr)
	if err == nil {
		n.interruptOnCancel(c)
	}
	return c, err
}

func (n sessionNet) ListenPacket(network, address string) (net.PacketConn, error) {
	c, err := n.Net.ListenPacket(network, address)
	if err == nil {
		n.interruptOnCancel(c)
	}
	return c, err
}

func (n sessionNet) DialUDP(network string, local, remote *net.UDPAddr) (transport.UDPConn, error) {
	c, err := n.Net.DialUDP(network, local, remote)
	if err == nil {
		n.interruptOnCancel(c)
	}
	return c, err
}

// SessionNet gives each peer its own cancellation boundary for ICE writes.
func SessionNet(ctx context.Context, network transport.Net) transport.Net {
	return sessionNet{Net: network, ctx: ctx}
}
