package portforward

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	"github.com/quic-go/quic-go"
	"xdesk/server/internal/qstream"
)

const (
	quicReady byte = 20 + iota
	quicOpen
	quicOpenResult
	quicOpenUDP
	maxMetadata = 2048
)

func hostQUICConfig() *quic.Config {
	config := qstream.QUICConfig()
	config.MaxIncomingStreams = maxRuleConnections + 1 // one authentication stream
	config.MaxIncomingUniStreams = -1
	config.EnableDatagrams = false
	return config
}

type QUICClient struct {
	conn quic.Connection
}

func ConnectQUIC(ctx context.Context, endpoints []string, certHash, token string) (*QUICClient, error) {
	conn, control, err := qstream.DialAuthenticated(ctx, endpoints, certHash, token)
	if err != nil {
		return nil, err
	}
	_ = control.SetReadDeadline(deadline(ctx, openTimeout))
	kind, data, err := qstream.ReadFramed(control, maxMetadata)
	if err == nil {
		if kind != quicReady {
			err = ErrProtocol
		} else {
			err = decodeReady(data)
		}
	}
	if err != nil {
		_ = conn.CloseWithError(0, "")
		return nil, err
	}
	_ = control.Close()
	return &QUICClient{conn: conn}, nil
}

func (c *QUICClient) Done() <-chan struct{} { return c.conn.Context().Done() }
func (c *QUICClient) Close() error          { return c.conn.CloseWithError(0, "") }

func (c *QUICClient) Bridge(ctx context.Context, local *net.TCPConn, rule, host string, port uint16, ready func()) error {
	openCtx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	req := openRequest{Rule: rule, Host: host, Port: port}
	if !req.valid() {
		return ErrProtocol
	}
	d, err := c.conn.OpenStreamSync(openCtx)
	if err != nil {
		return err
	}
	stream := quicDuplex{d}
	graceful := false
	defer func() {
		if !graceful {
			stream.abort()
		}
	}()
	stop := context.AfterFunc(ctx, stream.abort)
	defer stop()
	_ = stream.SetDeadline(deadline(openCtx, openTimeout))
	payload, _ := json.Marshal(req)
	if err := qstream.WriteFramed(stream, quicOpen, payload); err != nil {
		return err
	}
	kind, reply, err := qstream.ReadFramed(stream, maxMetadata)
	if err != nil {
		return err
	}
	if kind != quicOpenResult {
		return ErrProtocol
	}
	if err := decodeResult(reply); err != nil {
		return err
	}
	_ = stream.SetDeadline(time.Time{})
	ready()
	splice(ctx, local, stream, func() {
		_ = local.Close()
		stream.abort()
	})
	graceful = true
	return nil
}

// ServeQUIC handles one authenticated controller on this listener.
func ServeQUIC(ctx, accept context.Context, listener *quic.Listener, token string, host *Host) error {
	conn, control, err := qstream.AcceptAuthenticated(accept, listener, token)
	if err != nil {
		return err
	}
	defer conn.CloseWithError(0, "")
	_ = control.SetWriteDeadline(deadline(ctx, openTimeout))
	session, err := host.Begin(ctx)
	if sendErr := qstream.WriteFramed(control, quicReady, encodeReply(err, forwardVersion)); sendErr != nil {
		if session != nil {
			session.Close()
		}
		return sendErr
	}
	_ = control.Close()
	if err != nil {
		// Wait briefly for the peer to read its denial and close the connection.
		select {
		case <-conn.Context().Done():
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
		return err
	}
	defer session.Close()
	stop := context.AfterFunc(session.ctx, func() { _ = conn.CloseWithError(0, "") })
	defer stop()
	for {
		stream, err := conn.AcceptStream(session.ctx)
		if err != nil {
			return err
		}
		go serveQUICStream(session, quicDuplex{stream})
	}
}

func serveQUICStream(session *Session, stream quicDuplex) {
	graceful := false
	defer func() {
		if !graceful {
			stream.abort()
		}
	}()
	_ = stream.SetDeadline(time.Now().Add(openTimeout))
	kind, data, err := qstream.ReadFramed(stream, maxMetadata)
	if err != nil || kind != quicOpen && kind != quicOpenUDP {
		return
	}
	var req openRequest
	if json.Unmarshal(data, &req) != nil || !req.valid() {
		return
	}
	open := session.Open
	if kind == quicOpenUDP {
		open = session.OpenUDP
	}
	target, openErr := open(stream.Context(), req.Rule, req.Host, req.Port)
	if target != nil {
		defer target.Close()
	}
	// Connecting to the target has a separate deadline from reporting the result.
	_ = stream.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := qstream.WriteFramed(stream, quicOpenResult, encodeResult(openErr)); err != nil {
		return
	}
	if openErr != nil {
		_ = stream.CloseWrite()
		stream.CancelRead(0)
		graceful = true
		return
	}
	_ = stream.SetDeadline(time.Time{})
	if kind == quicOpenUDP {
		bridgeTargetUDP(session.ctx, target.Conn(), stream)
		return
	}
	socket := target.Conn().(*net.TCPConn)
	splice(session.ctx, socket, stream, func() {
		_ = socket.Close()
		stream.abort()
	})
	graceful = true
}

type quicDuplex struct{ quic.Stream }

func (s quicDuplex) CloseWrite() error { return s.Stream.Close() }
func (s quicDuplex) abort() {
	s.CancelRead(0)
	s.CancelWrite(0)
}

func deadline(ctx context.Context, max time.Duration) time.Time {
	limit := time.Now().Add(max)
	if actual, ok := ctx.Deadline(); ok && actual.Before(limit) {
		return actual
	}
	return limit
}

func (c *QUICClient) openUDP(ctx context.Context, req openRequest) (datagramFlow, error) {
	if !req.valid() {
		return nil, ErrProtocol
	}
	openCtx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	d, err := c.conn.OpenStreamSync(openCtx)
	if err != nil {
		return nil, err
	}
	stream := quicDuplex{d}
	stop := context.AfterFunc(ctx, stream.abort)
	defer stop()
	_ = stream.SetDeadline(deadline(openCtx, openTimeout))
	payload, _ := json.Marshal(req)
	if err = qstream.WriteFramed(stream, quicOpenUDP, payload); err == nil {
		var kind byte
		var reply []byte
		kind, reply, err = qstream.ReadFramed(stream, maxMetadata)
		if err == nil {
			if kind != quicOpenResult {
				err = ErrProtocol
			} else {
				err = decodeResult(reply)
			}
		}
	}
	if err != nil {
		stream.abort()
		return nil, err
	}
	_ = stream.SetDeadline(time.Time{})
	return stream, nil
}

const (
	quicUDPConnect quic.StreamErrorCode = 1 + iota
	quicUDPRefused
	quicUDPTimeout
)

func (s quicDuplex) receiveDatagram() ([]byte, error) {
	payload, err := readDatagram(s)
	var reset *quic.StreamError
	if errors.As(err, &reset) && reset.Remote {
		switch reset.ErrorCode {
		case quicUDPConnect:
			return nil, ErrConnect
		case quicUDPRefused:
			return nil, ErrRefused
		case quicUDPTimeout:
			return nil, ErrTimeout
		}
	}
	return payload, err
}

func (s quicDuplex) sendDatagram(payload []byte) error { return writeDatagram(s, payload) }
func (s quicDuplex) closeDatagrams()                   { s.abort() }

func (s quicDuplex) failDatagrams(err error) {
	code := quicUDPConnect
	switch err {
	case ErrRefused:
		code = quicUDPRefused
	case ErrTimeout:
		code = quicUDPTimeout
	}
	s.CancelWrite(code)
	s.CancelRead(0)
}
