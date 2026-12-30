package viewer

import (
	"context"
	"errors"
	"log"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/stream"
)

const quicSignalRecoveryLimit = 5 * time.Second

func (s *Session) stopSignalWithContext(conn *websocket.Conn) func() bool {
	return context.AfterFunc(s.ctx, func() { _ = conn.Close() })
}

func (s *Session) resumeQUICSignaling(a *attempt, endpoint string, previous *websocket.Conn, welcome stream.SignalWelcome, cause error) (*websocket.Conn, *sessionRejection) {
	if !welcome.QUICResume || !s.connected.Load() || s.getMode() != "quic" ||
		!s.gotFirstFrame.Load() || stream.WSFailure(cause) == "" {
		return nil, nil
	}
	s.wsMu.Lock()
	if !s.live(a) || s.ws != previous || len(s.reconnectCh) != 0 {
		s.wsMu.Unlock()
		return nil, nil
	}
	s.ws = nil
	s.wsMu.Unlock()
	_ = previous.Close()

	log.Printf("[transport] session=%s QUIC signaling interrupted reason=%s", a.id, stream.WSFailure(cause))
	ctx, cancel := context.WithTimeout(s.ctx, quicSignalRecoveryLimit)
	defer cancel()
	endpoint += "&resume_peer=" + url.QueryEscape(welcome.To) + "&resume_session=" + url.QueryEscape(a.id)
	backoff := time.NewTicker(350 * time.Millisecond)
	defer backoff.Stop()
	for {
		conn, resumed, err := stream.DialSignalingWithWelcome(ctx, endpoint, s.cfg.Token)
		if err == nil {
			s.wsMu.Lock()
			ok := s.live(a) && len(s.reconnectCh) == 0 && resumed.To == welcome.To && resumed.ResumedSession == a.id && resumed.QUICResume
			if ok {
				s.ws = conn
			}
			s.wsMu.Unlock()
			if !ok {
				_ = conn.Close()
				return nil, nil
			}
			log.Printf("[transport] session=%s QUIC signaling restored", a.id)
			return conn, nil
		}
		if rejection := dialRejection(err); rejection != nil {
			return nil, rejection
		}
		var closed *websocket.CloseError
		if errors.As(err, &closed) && closed.Code == websocket.ClosePolicyViolation {
			return nil, nil
		}
		s.wsMu.Lock()
		keepTrying := s.live(a) && len(s.reconnectCh) == 0
		s.wsMu.Unlock()
		if !keepTrying {
			return nil, nil
		}
		select {
		case <-ctx.Done():
			return nil, nil
		case <-backoff.C:
		}
	}
}
