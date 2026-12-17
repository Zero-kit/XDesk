package relay

import (
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/auth"
)

const (
	wsRelayPairTimeout = 15 * time.Second
	wsRelayMaxMessage  = 8 * 1024 * 1024
)

type relayPeer struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func (p *relayPeer) writeMessage(msgType int, data []byte) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return p.conn.WriteMessage(msgType, data)
}

type wsRelaySession struct {
	mu         sync.Mutex
	host       *relayPeer
	controller *relayPeer
	readyCh    chan struct{}
	readyOnce  sync.Once
	closeOnce  sync.Once
}

func (s *wsRelaySession) markReady() {
	s.readyOnce.Do(func() {
		close(s.readyCh)
	})
}

func (s *wsRelaySession) closeBoth() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		h := s.host
		c := s.controller
		s.mu.Unlock()
		if h != nil {
			_ = h.conn.Close()
		}
		if c != nil {
			_ = c.conn.Close()
		}
	})
}

// WSRelay pairs same-account host and controller WebSocket connections on /ws/relay
// and forwards binary/text frames over a single TCP port.
type WSRelay struct {
	authMgr  *auth.Manager
	upgrader websocket.Upgrader
	mu       sync.Mutex
	sessions map[string]*wsRelaySession
}

// NewWSRelay creates a single-port WebSocket media/control relay handler.
func NewWSRelay(authMgr *auth.Manager) *WSRelay {
	return &WSRelay{
		authMgr: authMgr,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  64 * 1024,
			WriteBufferSize: 64 * 1024,
			CheckOrigin:     func(r *http.Request) bool { return true },
		},
		sessions: make(map[string]*wsRelaySession),
	}
}

func (r *WSRelay) ServeWS(w http.ResponseWriter, req *http.Request) {
	token := auth.ExtractBearer(req)
	if token == "" {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	claims, err := r.authMgr.VerifyToken(token)
	if err != nil {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	sessionID := strings.TrimSpace(req.URL.Query().Get("session_id"))
	role := strings.TrimSpace(req.URL.Query().Get("role"))
	if sessionID == "" || (role != "host" && role != "controller") {
		http.Error(w, `{"error":"invalid_session_or_role"}`, http.StatusBadRequest)
		return
	}

	conn, err := r.upgrader.Upgrade(w, req, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(wsRelayMaxMessage)

	me := &relayPeer{conn: conn}
	key := claims.UserID + ":" + sessionID

	r.mu.Lock()
	sess := r.sessions[key]
	if sess == nil {
		sess = &wsRelaySession{readyCh: make(chan struct{})}
		r.sessions[key] = sess
	}
	r.mu.Unlock()

	cleanupSession := func() {
		sess.closeBoth()
		r.mu.Lock()
		if r.sessions[key] == sess {
			delete(r.sessions, key)
		}
		r.mu.Unlock()
	}
	defer cleanupSession()

	sess.mu.Lock()
	if role == "host" {
		if sess.host != nil {
			_ = sess.host.conn.Close()
		}
		sess.host = me
	} else {
		if sess.controller != nil {
			_ = sess.controller.conn.Close()
		}
		sess.controller = me
	}
	pairedNow := sess.host != nil && sess.controller != nil
	sess.mu.Unlock()

	if pairedNow {
		sess.markReady()
	} else {
		timer := time.NewTimer(wsRelayPairTimeout)
		select {
		case <-sess.readyCh:
			timer.Stop()
		case <-timer.C:
			return
		case <-req.Context().Done():
			timer.Stop()
			return
		}
	}

	sess.mu.Lock()
	var peer *relayPeer
	if role == "host" {
		peer = sess.controller
	} else {
		peer = sess.host
	}
	sess.mu.Unlock()
	if peer == nil {
		return
	}

	log.Printf("[ws-relay] paired session=%s role=%s user=%s", sessionID, role, claims.UserID)

	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if err := peer.writeMessage(msgType, data); err != nil {
			return
		}
	}
}
