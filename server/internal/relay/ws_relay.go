package relay

import (
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/auth"
)

func allowRelayOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "tauri" || host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "tauri.localhost" {
		return true
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwd != "" && strings.EqualFold(u.Host, fwd) {
		return true
	}
	return false
}

const (
	wsRelayPairTimeout     = 15 * time.Second
	wsRelayMaxMessage      = stream.MaxVideoFrameSize + stream.RelayVideoHeader
	wsRelayPingInterval    = 25 * time.Second
	wsRelayReadWait        = 65 * time.Second
	wsRelayHiQueueCap      = 64
	wsRelayVideoQueueCap   = 32
	wsRelayMaxQueued       = 8 << 20
	wsRelayCtrlReadMax     = 1 << 20
	wsRelayKeyframeMinGap  = 1 * time.Second
)

var wsRelayKeyframeReqPkt = []byte("\x03{\"type\":\"keyframe.req\"}")

type relayMsg struct {
	msgType int
	data    []byte
}

type relayPeer struct {
	conn         *websocket.Conn
	hiCh         chan relayMsg
	videoCh      chan relayMsg
	doneCh       chan struct{}
	queued       atomic.Int64
	lastKeyframe atomic.Int64 // unix nano
	once         sync.Once
}

func newRelayPeer(conn *websocket.Conn) *relayPeer {
	p := &relayPeer{
		conn:    conn,
		hiCh:    make(chan relayMsg, wsRelayHiQueueCap),
		videoCh: make(chan relayMsg, wsRelayVideoQueueCap),
		doneCh:  make(chan struct{}),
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

func (p *relayPeer) isClosed() bool {
	select {
	case <-p.doneCh:
		return true
	default:
		return false
	}
}

func (p *relayPeer) requestKeyframe() {
	now := time.Now().UnixNano()
	prev := p.lastKeyframe.Load()
	if prev != 0 && now-prev < wsRelayKeyframeMinGap.Nanoseconds() {
		return
	}
	if !p.lastKeyframe.CompareAndSwap(prev, now) {
		return
	}
	select {
	case <-p.doneCh:
	case p.hiCh <- relayMsg{msgType: websocket.BinaryMessage, data: wsRelayKeyframeReqPkt}:
	default:
	}
}

func (p *relayPeer) enqueue(msgType int, data []byte, sender *relayPeer) bool {
	if p.isClosed() {
		return false
	}
	// Route video frames to a separate droppable queue so control/input/audio stay responsive.
	if msgType == websocket.BinaryMessage && len(data) >= 2 && data[0] == 0x01 {
		isKey := (data[1] & 1) != 0
		n := int64(len(data))
		if p.queued.Add(n) > wsRelayMaxQueued {
			p.queued.Add(-n)
			if !isKey && sender != nil {
				sender.requestKeyframe()
			}
			return true
		}
		select {
		case <-p.doneCh:
			p.queued.Add(-n)
			return false
		case p.videoCh <- relayMsg{msgType: msgType, data: data}:
			return true
		default:
			p.queued.Add(-n)
			// Slow receiver: drop non-keyframe and request an IDR instead of killing the session.
			if sender != nil {
				sender.requestKeyframe()
			}
			return true
		}
	}

	n := int64(len(data))
	if p.queued.Add(n) > wsRelayMaxQueued {
		p.queued.Add(-n)
		return false
	}
	select {
	case <-p.doneCh:
		p.queued.Add(-n)
		return false
	case p.hiCh <- relayMsg{msgType: msgType, data: data}:
		return true
	default:
		p.queued.Add(-n)
		return false
	}
}

func (p *relayPeer) writeMsg(msg relayMsg) bool {
	p.queued.Add(-int64(len(msg.data)))
	_ = p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return p.conn.WriteMessage(msg.msgType, msg.data) == nil
}

func (p *relayPeer) writeLoop() {
	ticker := time.NewTicker(wsRelayPingInterval)
	defer ticker.Stop()
	defer p.close()
	for {
		// Always drain high-priority control/input/audio frames before video frames.
		select {
		case <-p.doneCh:
			return
		case msg := <-p.hiCh:
			if !p.writeMsg(msg) {
				return
			}
			continue
		default:
		}

		select {
		case <-p.doneCh:
			return
		case msg := <-p.hiCh:
			if !p.writeMsg(msg) {
				return
			}
		case msg := <-p.videoCh:
			if !p.writeMsg(msg) {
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
			CheckOrigin:     allowRelayOrigin,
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
	if role == "host" {
		conn.SetReadLimit(wsRelayMaxMessage)
	} else {
		conn.SetReadLimit(wsRelayCtrlReadMax)
	}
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
	sess.mu.Lock()
	var displaced *relayPeer
	if role == "host" {
		displaced, sess.host = sess.host, me
	} else {
		displaced, sess.controller = sess.controller, me
	}
	pairedNow := sess.host != nil && sess.controller != nil
	sess.mu.Unlock()
	r.mu.Unlock()
	if displaced != nil {
		displaced.close()
	}

	defer func() {
		r.mu.Lock()
		sess.mu.Lock()
		current := r.sessions[key] == sess && (sess.controller == me || sess.host == me)
		if current {
			delete(r.sessions, key)
		}
		sess.mu.Unlock()
		r.mu.Unlock()
		if current {
			sess.closeBoth()
		} else {
			me.close()
		}
	}()

	if pairedNow {
		sess.markReady()
	} else {
		timer := time.NewTimer(wsRelayPairTimeout)
		select {
		case <-sess.readyCh:
			timer.Stop()
		case <-timer.C:
			return
		case <-me.doneCh:
			timer.Stop()
			return
		case <-req.Context().Done():
			timer.Stop()
			return
		}
	}

	log.Printf("[ws-relay] paired session=%s role=%s user=%s", sessionID, role, claims.UserID)

	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(wsRelayReadWait))
		sess.mu.Lock()
		sender, peer := sess.host, sess.controller
		if role == "controller" {
			sender, peer = peer, sender
		}
		ok := sender == me && peer != nil && peer.enqueue(msgType, data, sender)
		sess.mu.Unlock()
		if !ok {
			return
		}
	}
}
