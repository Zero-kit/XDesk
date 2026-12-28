package portforward

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net"
	"sync/atomic"
	"time"
)

const (
	maxUDPDatagram = framePayload
	// Receive the full packet so Windows can discard oversized UDP without a socket error.
	udpReadBuffer    = 1 << 16
	udpQueueSize     = 64
	udpIdleTimeout   = 60 * time.Second
	udpSweepInterval = 10 * time.Second
)

// Some platforms' default UDP send buffer is smaller than a supported packet.
func configureUDP(socket *net.UDPConn) error {
	if err := socket.SetWriteBuffer(udpReadBuffer); err != nil {
		_ = socket.Close()
		return err
	}
	return nil
}

type datagramFlow interface {
	receiveDatagram() ([]byte, error)
	sendDatagram([]byte) error
	closeDatagrams()
	failDatagrams(error)
}

type udpTransport interface {
	openUDP(context.Context, openRequest) (datagramFlow, error)
}

var udpClock = time.Now()
var nextOversizeLog atomic.Int64

func logOversizeDatagram() {
	now := int64(time.Since(udpClock))
	next := nextOversizeLog.Load()
	if now >= next && nextOversizeLog.CompareAndSwap(next, now+int64(time.Minute)) {
		log.Printf("port forward: dropped UDP datagram larger than %d bytes", maxUDPDatagram)
	}
}

type udpActivity struct{ last atomic.Int64 }

func (a *udpActivity) touch() { a.last.Store(int64(time.Since(udpClock))) }

func (a *udpActivity) watch(ctx context.Context, cancel context.CancelFunc) {
	ticker := time.NewTicker(udpSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if a.expired() {
				cancel()
				return
			}
		}
	}
}

func (a *udpActivity) expired() bool {
	return time.Since(udpClock)-time.Duration(a.last.Load()) >= udpIdleTimeout
}

// Both pumps stop when the flow, socket, or session closes. Policy changes
// close the socket directly through Target, waking the socket reader.
func bridgeTargetUDP(ctx context.Context, socket net.Conn, peer datagramFlow) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer peer.closeDatagrams()
	stop := context.AfterFunc(ctx, func() {
		_ = socket.Close()
		peer.closeDatagrams()
	})
	defer stop()
	fail := func(err error) {
		if ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
			peer.failDatagrams(connectError(err))
		}
	}
	var activity udpActivity
	activity.touch()
	go activity.watch(ctx, cancel)
	go func() {
		defer cancel()
		buf := make([]byte, udpReadBuffer)
		for ctx.Err() == nil {
			n, err := socket.Read(buf)
			if err != nil {
				fail(err)
				return
			}
			if n > maxUDPDatagram {
				logOversizeDatagram()
				continue
			}
			activity.touch()
			if peer.sendDatagram(buf[:n]) != nil {
				return
			}
		}
	}()
	for ctx.Err() == nil {
		payload, err := peer.receiveDatagram()
		if err != nil || ctx.Err() != nil {
			return
		}
		if _, err := socket.Write(payload); err != nil {
			fail(err)
			return
		}
		activity.touch()
	}
}

func readDatagram(r io.Reader) ([]byte, error) {
	var header [2]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	size := int(binary.BigEndian.Uint16(header[:]))
	if size > maxUDPDatagram {
		return nil, ErrProtocol
	}
	payload := make([]byte, size)
	_, err := io.ReadFull(r, payload)
	return payload, err
}

func writeDatagram(w io.Writer, payload []byte) error {
	if len(payload) > maxUDPDatagram {
		return ErrProtocol
	}
	frame := make([]byte, 2+len(payload))
	binary.BigEndian.PutUint16(frame, uint16(len(payload)))
	copy(frame[2:], payload)
	n, err := w.Write(frame)
	if err == nil && n != len(frame) {
		return io.ErrShortWrite
	}
	return err
}
