package qstream

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
)

type ClientConn struct {
	conn            quic.Connection
	ctrlStream      quic.Stream
	ctrlWriteMu     sync.Mutex
	onVideo         func(frame []byte, codec string)
	onCtrl          func([]byte)
	onDisconnect    func(error)
	latestStreamID  atomic.Uint64
	videoCallbackMu sync.Mutex

	activeMu   sync.Mutex
	activeRecv quic.ReceiveStream

	ctx        context.Context
	cancel     context.CancelFunc
	closedOnce sync.Once
}

func DialHappyEyeballs(
	ctx context.Context,
	endpoints []string,
	certSHA256, authToken string,
	onVideo func(frame []byte, codec string),
	onAudio func(uint16, []byte),
	onCtrl func([]byte),
	onDisconnect func(error),
) (*ClientConn, error) {
	conn, stream, err := DialAuthenticated(ctx, endpoints, certSHA256, authToken)
	if err != nil {
		return nil, err
	}

	cCtx, cCancel := context.WithCancel(context.Background())
	cc := &ClientConn{
		conn:         conn,
		ctrlStream:   stream,
		onVideo:      onVideo,
		onCtrl:       onCtrl,
		onDisconnect: onDisconnect,
		ctx:          cCtx,
		cancel:       cCancel,
	}
	go cc.ctrlReadLoop()
	go cc.acceptVideoLoop()
	if onAudio != nil {
		go cc.receiveAudio(onAudio)
	}
	return cc, nil
}

// DialAuthenticated opens the session's first bidirectional stream for
// authentication. Callers own that stream and the connection on success.
func DialAuthenticated(ctx context.Context, endpoints []string, certSHA256, authToken string) (quic.Connection, quic.Stream, error) {
	if len(endpoints) == 0 {
		return nil, nil, errors.New("no QUIC endpoints")
	}

	tlsCfg := ClientTLSConfig(certSHA256)
	qCfg := QUICConfig()

	dialCtx, dialCancel := context.WithCancel(ctx)
	defer dialCancel()

	type dialRes struct {
		conn quic.Connection
		err  error
	}
	ch := make(chan dialRes)
	var valid int
	for _, ep := range endpoints {
		ep = strings.TrimSpace(ep)
		if ep == "" {
			continue
		}
		valid++
		go func(addr string) {
			c, err := quic.DialAddr(dialCtx, addr, tlsCfg, qCfg)
			select {
			case ch <- dialRes{conn: c, err: err}:
			case <-dialCtx.Done():
				if c != nil {
					_ = c.CloseWithError(0, "superseded")
				}
			}
		}(ep)
	}
	if valid == 0 {
		return nil, nil, errors.New("no valid QUIC endpoints")
	}

	var winner quic.Connection
	var lastErr error
	for i := 0; i < valid; i++ {
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case res := <-ch:
			if res.conn != nil {
				if winner == nil {
					winner = res.conn
					dialCancel()
				} else {
					_ = res.conn.CloseWithError(0, "superseded")
				}
			} else if res.err != nil {
				lastErr = res.err
			}
		}
		if winner != nil {
			break
		}
	}
	if winner == nil {
		if lastErr == nil {
			lastErr = errors.New("all QUIC endpoints failed")
		}
		return nil, nil, lastErr
	}

	authCtx, cancelAuth := context.WithTimeout(ctx, 4*time.Second)
	defer cancelAuth()
	stream, err := winner.OpenStreamSync(authCtx)
	if err == nil {
		err = exchangeAuth(authCtx, stream, func() error {
			if err := WriteFramed(stream, MsgAuth, []byte(authToken)); err != nil {
				return err
			}
			msgType, _, err := ReadFramed(stream, 4096)
			if err != nil {
				return err
			}
			if msgType != MsgAuthOK {
				return errors.New("auth rejected")
			}
			return nil
		})
	}
	if err != nil {
		_ = winner.CloseWithError(1, "auth failed")
		return nil, nil, err
	}

	return winner, stream, nil
}

func (cc *ClientConn) SendCtrl(payload []byte) error {
	cc.ctrlWriteMu.Lock()
	defer cc.ctrlWriteMu.Unlock()
	if cc.ctx.Err() != nil {
		return cc.ctx.Err()
	}
	return WriteFramed(cc.ctrlStream, MsgCtrl, payload)
}

func (cc *ClientConn) SendInput(payload []byte) error {
	if cc.ctx.Err() != nil {
		return cc.ctx.Err()
	}
	if err := cc.conn.SendDatagram(payload); err == nil {
		return nil
	}
	cc.ctrlWriteMu.Lock()
	defer cc.ctrlWriteMu.Unlock()
	return WriteFramed(cc.ctrlStream, MsgInput, payload)
}

func (cc *ClientConn) ctrlReadLoop() {
	for {
		msgType, payload, err := ReadFramed(cc.ctrlStream, 1<<20)
		if err != nil {
			cc.handleDrop(err)
			return
		}
		if msgType == MsgCtrl && cc.onCtrl != nil {
			cc.onCtrl(payload)
		}
	}
}

func (cc *ClientConn) acceptVideoLoop() {
	for {
		stream, err := cc.conn.AcceptUniStream(cc.ctx)
		if err != nil {
			cc.handleDrop(err)
			return
		}
		id := cc.latestStreamID.Add(1)
		cc.activeMu.Lock()
		prev := cc.activeRecv
		cc.activeRecv = stream
		cc.activeMu.Unlock()
		if prev != nil {
			prev.CancelRead(0)
		}
		go cc.readVideoStream(id, stream)
	}
}

func (cc *ClientConn) readVideoStream(id uint64, stream quic.ReceiveStream) {
	for {
		codecByte, frame, err := ReadFramed(stream, MaxVideoFrameSize)
		if err != nil {
			return
		}
		if cc.latestStreamID.Load() != id {
			stream.CancelRead(0)
			return
		}
		if cc.onVideo != nil && len(frame) > 0 {
			codec := "H.264"
			switch codecByte {
			case CodecH265:
				codec = "H.265"
			case CodecAV1:
				codec = "AV1"
			}
			cc.videoCallbackMu.Lock()
			if cc.latestStreamID.Load() == id {
				cc.onVideo(frame, codec)
			}
			cc.videoCallbackMu.Unlock()
		}
	}
}

func (cc *ClientConn) handleDrop(err error) {
	alreadyClosed := cc.ctx.Err() != nil
	fired := false
	cc.closedOnce.Do(func() {
		fired = true
		cc.cancel()
		_ = cc.conn.CloseWithError(0, "disconnected")
	})
	if fired && !alreadyClosed && err != nil && cc.onDisconnect != nil {
		cc.onDisconnect(err)
	}
}

func (cc *ClientConn) Close() {
	cc.closedOnce.Do(func() {
		cc.cancel()
		cc.activeMu.Lock()
		if cc.activeRecv != nil {
			cc.activeRecv.CancelRead(0)
			cc.activeRecv = nil
		}
		cc.activeMu.Unlock()
		_ = cc.conn.CloseWithError(0, "closed")
	})
}

func (cc *ClientConn) RemoteAddr() string {
	if cc == nil || cc.conn == nil || cc.conn.RemoteAddr() == nil {
		return ""
	}
	return cc.conn.RemoteAddr().String()
}
