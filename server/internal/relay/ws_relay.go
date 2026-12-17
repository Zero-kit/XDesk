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
	wsRelayPairTimeout  = 15 * time.Second
	wsRelayMaxMessage   = 8 * 1024 * 1024
	wsRelayPingInterval = 25 * time.Second
	wsRelayReadWait     = 65 * time.Second
	wsRelaySendQueueCap = 64
)

type relayMsg struct {
	msgType int
	data    []byte
}

type relayPeer struct {
	conn   *websocket.Conn
	sendCh chan relayMsg
	doneCh chan struct{}
	once   sync.Once
}

func newRelayPeer(conn *websocket.Conn) *relayPeer {
	p := &relayPeer{
		conn:   conn,
		sendCh: make(chan relayMsg, wsRelaySendQueueCap),
		doneCh: make(chan struct{}),
	}
	go p.writeLoop()
	return p
}

func (p *relayPeer) close() {
	p.once.Do(func() {
		close(p.doneCh)
		_ = p.conn.Close()
	})
}

func (p *relayPeer) enqueue(msgType int, data []byte) bool {
	select {
	case <-p.doneCh:
		return false
	case p.sendCh <- relayMsg{msgType: msgType, data: data}:
		return true
	default:
		// Receiver is too slow to keep up; fail fast instead of stalling sender's read loop.
		return false
	}
}

func (p *relayPeer) writeLoop() {
	ticker := time.NewTicker(wsRelayPingInterval)
	defer ticker.Stop()
	defer p.close()
	for {
		select {
		case <-p.doneCh:
			return
		case msg := <-p.sendCh:
			_ = p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := p.conn.WriteMessage(msg.msgType, msg.data); err != nil {
				return
			}
		case <-ticker.C:
			_ = p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := p.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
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
			h.close()
		}
		if c != nil {
			c.close()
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
	_ = conn.SetReadDeadline(time.Now().Add(wsRelayReadWait))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(wsRelayReadWait))
		return nil
	})

	me := newRelayPeer(conn)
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
			sess.host.close()
		}
		sess.host = me
	} else {
		if sess.controller != nil {
			sess.controller.close()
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
		_ = conn.SetReadDeadline(time.Now().Add(wsRelayReadWait))
		if !peer.enqueue(msgType, data) {
			return
		}
	}
}
