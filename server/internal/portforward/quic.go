package portforward

import (
	"context"
	"encoding/json"
	"net"
	"time"

	"github.com/quic-go/quic-go"
	"xdesk/server/internal/qstream"
)

const (
	quicReady byte = 20 + iota
	quicOpen
	quicOpenResult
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
			err = decodeResult(data, ProtocolVersion)
		}
	}
	if err != nil {
		_ = conn.CloseWithError(0, "")
		return nil, err
	}
	_ = control.Close()
	return &QUICClient{conn}, nil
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
	if err := decodeResult(reply, 0); err != nil {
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
	if sendErr := qstream.WriteFramed(control, quicReady, encodeResult(ProtocolVersion, err)); sendErr != nil {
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
	if err != nil || kind != quicOpen {
		return
	}
	var req openRequest
	if json.Unmarshal(data, &req) != nil || !req.valid() {
		return
	}
	target, openErr := session.Open(stream.Context(), req.Rule, req.Host, req.Port)
	if target != nil {
		defer target.Close()
	}
	// Connecting to the target has a separate deadline from reporting the result.
	_ = stream.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := qstream.WriteFramed(stream, quicOpenResult, encodeResult(0, openErr)); err != nil {
		return
	}
	if openErr != nil {
		_ = stream.CloseWrite()
		stream.CancelRead(0)
		graceful = true
		return
	}
	_ = stream.SetDeadline(time.Time{})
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
