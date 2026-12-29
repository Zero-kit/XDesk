package relay

import (
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/stream"
)

func allowRelayOrigin(r *http.Request) bool {
	return stream.AllowOrigin(r, r.Header.Get("Origin"))
}

const (
	wsRelayPairTimeout   = 15 * time.Second
	wsRelayMaxMessage    = stream.MaxVideoFrameSize + stream.RelayVideoHeader + relaywire.Overhead
	wsRelayPingInterval  = 25 * time.Second
	wsRelayReadWait      = 65 * time.Second
	wsRelayHiQueueCap    = 128
	wsRelayBulkQueueCap  = 256
	wsRelayVideoQueueCap = stream.RelayVideoQueueFrames
	wsRelayMaxQueued     = stream.RelayQueueBytes
	wsRelayCtrlReadMax   = 1<<20 + relaywire.Overhead
)

type relayMsg struct {
	msgType int
	data    []byte
	at      time.Time
	sender  *relayPeer
}

func (m relayMsg) RelayVideoInfo() ([]byte, time.Time) { return m.data, m.at }

type relayPeer struct {
	conn          *websocket.Conn
	userID        string
	authSessionID string
	hiCh          chan relayMsg
	bulkCh        chan relayMsg
	videoCh       chan relayMsg
	video         stream.RelayVideoQueue[relayMsg]
	doneCh        chan struct{}
	queued        atomic.Int64
	once          sync.Once
}

func newRelayPeer(conn *websocket.Conn, userID, authSessionID string) *relayPeer {
	p := &relayPeer{
		conn:          conn,
		userID:        userID,
		authSessionID: authSessionID,
		hiCh:          make(chan relayMsg, wsRelayHiQueueCap),
		bulkCh:        make(chan relayMsg, wsRelayBulkQueueCap),
		videoCh:       make(chan relayMsg, wsRelayVideoQueueCap),
		doneCh:        make(chan struct{}),
	}
	go p.writeLoop()
	return p
}

var traceRelayStats = os.Getenv("XDESK_RECOVERY_STATS") == "1"

func (p *relayPeer) close() {
	p.once.Do(func() {
		if traceRelayStats {
			st := p.video.Stats()
			if st.Dwell.Count > 0 || st.Dropped > 0 {
				log.Printf("[recovery] relay_video frames=%d dwell_p50_ms=%.1f dwell_p95_ms=%.1f dwell_p99_ms=%.1f dropped=%d key_reqs=%d",
					st.Dwell.Count, st.Dwell.P50Ms, st.Dwell.P95Ms, st.Dwell.P99Ms, st.Dropped, st.KeyRequests)
			}
		}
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

func (p *relayPeer) requestKeyframe(refresh stream.RelayRefresh) {
	p.enqueueClass(websocket.BinaryMessage, []byte{relaywire.Feedback, byte(refresh)}, nil, relaywire.Feedback, 0)
}

func (p *relayPeer) enqueueClass(msgType int, data []byte, sender *relayPeer, lane, flags byte) bool {
	if p.isClosed() {
		return false
	}
	if lane == relaywire.Video {
		msg := relayMsg{msgType: msgType, data: data, at: time.Now(), sender: sender}
		if refresh := p.video.PushClassified(p.videoCh, &p.queued, msg, flags&relaywire.Key != 0, flags&relaywire.Independent != 0, flags&relaywire.Disposable != 0); refresh != stream.RelayOK && sender != nil {
			sender.requestKeyframe(refresh)
		}
		return !p.isClosed()
	}

	if lane == relaywire.Ordered {
		return p.enqueueOrdered(msgType, data, sender)
	}
	targetCh := p.hiCh
	if lane == relaywire.Bulk {
		targetCh = p.bulkCh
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
	case targetCh <- relayMsg{msgType: msgType, data: data}:
		return true
	default:
		p.queued.Add(-n)
		return false
	}
}

// Tool sessions and desktop file transfers must preserve packet order.
func (p *relayPeer) enqueueOrdered(msgType int, data []byte, sender *relayPeer) bool {
	if msgType != websocket.BinaryMessage || len(data) == 0 || len(data) > wsRelayCtrlReadMax {
		return false
	}
	if p.isClosed() || (sender != nil && sender.isClosed()) {
		return false
	}
	n := int64(len(data))
	msg := relayMsg{msgType: msgType, data: data}
	reserve := func() bool {
		if p.queued.Add(n) <= wsRelayMaxQueued {
			return true
		}
		p.queued.Add(-n)
		return false
	}
	// A healthy receiver normally has both byte and channel capacity. Do
	// not allocate a timer for every packet on this path.
	reserved := reserve()
	if reserved {
		select {
		case p.bulkCh <- msg:
			return true
		default:
		}
	}
	var senderDone <-chan struct{}
	if sender != nil {
		senderDone = sender.doneCh
	}
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	if !reserved {
		retry := time.NewTicker(10 * time.Millisecond)
		defer retry.Stop()
		for !reserved {
			select {
			case <-senderDone:
				return false
			case <-p.doneCh:
				return false
			case <-deadline.C:
				return false
			case <-retry.C:
				reserved = reserve()
			}
		}
	}
	select {
	case p.bulkCh <- msg:
		return true
	case <-senderDone:
	case <-p.doneCh:
	case <-deadline.C:
	}
	p.queued.Add(-n)
	return false
}

func (p *relayPeer) writeMsg(msg relayMsg) bool {
	if !msg.at.IsZero() {
		send, refresh := p.video.Take(p.videoCh, &p.queued, msg, time.Now())
		if refresh != stream.RelayOK && msg.sender != nil {
			msg.sender.requestKeyframe(refresh)
		}
		if !send {
			return true
		}
	} else {
		p.queued.Add(-int64(len(msg.data)))
	}
	_ = p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return p.conn.WriteMessage(msg.msgType, msg.data) == nil
}

func (p *relayPeer) writeLoop() {
	ticker := time.NewTicker(wsRelayPingInterval)
	defer ticker.Stop()
	defer p.close()
	for {
		// Always drain high-priority interactive input/audio/control before bulk or video.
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
		case msg := <-p.bulkCh:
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

// A cross-account pair is scoped to the live grant, even if an unrelated
// invitation later uses the same client-generated session ID.
type relayRouteKey struct {
	user, session string
	grant         <-chan struct{}
}

// WSRelay forwards encrypted records between authorized endpoints.
type WSRelay struct {
	ValidateForward  func(userID, authSessionID, sessionID, role string) bool
	AuthorizeDesktop func(userID, authSessionID, sessionID, role string) <-chan struct{}
	authMgr          *auth.Manager
	upgrader         websocket.Upgrader
	mu               sync.Mutex
	sessions         map[relayRouteKey]*wsRelaySession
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
		sessions: make(map[relayRouteKey]*wsRelaySession),
	}
}

// DisconnectSession closes active WS relay sessions associated with the revoked auth session.
func (r *WSRelay) DisconnectSession(userID, authSessionID string) {
	if r == nil || authSessionID == "" {
		return
	}
	var toClose []*wsRelaySession
	r.mu.Lock()
	for _, sess := range r.sessions {
		sess.mu.Lock()
		match := (sess.host != nil && sess.host.userID == userID && sess.host.authSessionID == authSessionID) ||
			(sess.controller != nil && sess.controller.userID == userID && sess.controller.authSessionID == authSessionID)
		sess.mu.Unlock()
		if match {
			toClose = append(toClose, sess)
		}
	}
	r.mu.Unlock()
	for _, sess := range toClose {
		sess.closeBoth()
	}
}

// DisconnectUser closes active WS relay sessions for userID except keepSessionID (if non-empty).
func (r *WSRelay) DisconnectUser(userID, keepSessionID string) {
	if r == nil || userID == "" {
		return
	}
	var toClose []*wsRelaySession
	r.mu.Lock()
	for _, sess := range r.sessions {
		sess.mu.Lock()
		match := (sess.host != nil && sess.host.userID == userID && (keepSessionID == "" || sess.host.authSessionID != keepSessionID)) ||
			(sess.controller != nil && sess.controller.userID == userID && (keepSessionID == "" || sess.controller.authSessionID != keepSessionID))
		sess.mu.Unlock()
		if match {
			toClose = append(toClose, sess)
		}
	}
	r.mu.Unlock()
	for _, sess := range toClose {
		sess.closeBoth()
	}
}

func (r *WSRelay) ServeWS(w http.ResponseWriter, req *http.Request) {
	query := req.URL.Query()
	sessionID := strings.TrimSpace(query.Get("session_id"))
	role := query.Get("role")
	if sessionID == "" || len(query["role"]) != 1 || (role != "host" && role != "controller") {
		http.Error(w, `{"error":"invalid_session_or_role"}`, http.StatusBadRequest)
		return
	}
	claims, err := r.authMgr.VerifyRequestToken(req, role)
	if err != nil {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	forward := strings.HasPrefix(sessionID, "hl_pf_")
	if forward &&
		(r.ValidateForward == nil || !r.ValidateForward(claims.UserID, claims.SessionID, sessionID, role)) {
		http.Error(w, `{"error":"invalid_forward_session"}`, http.StatusForbidden)
		return
	}
	var desktopDone <-chan struct{}
	if !forward {
		if r.AuthorizeDesktop != nil {
			desktopDone = r.AuthorizeDesktop(claims.UserID, claims.SessionID, sessionID, role)
		}
		if r.AuthorizeDesktop == nil || (role == "host" && desktopDone == nil) {
			http.Error(w, `{"error":"invalid_relay_session"}`, http.StatusForbidden)
			return
		}
	}

	conn, err := r.upgrader.Upgrade(w, req, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	expiry := time.AfterFunc(time.Until(time.Unix(claims.ExpiresAt, 0)), func() { _ = conn.Close() })
	defer expiry.Stop()
	if !forward {
		// Existing controllers open this WebSocket before requesting relay over signaling.
		// Leave that connection isolated until signaling authorizes it for this login.
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for desktopDone == nil {
			select {
			case <-req.Context().Done():
				return
			case <-timer.C:
				_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "relay authorization required"), time.Now().Add(time.Second))
				return
			case <-ticker.C:
				desktopDone = r.AuthorizeDesktop(claims.UserID, claims.SessionID, sessionID, role)
			}
		}
		finished := make(chan struct{})
		defer close(finished)
		go func() {
			select {
			case <-desktopDone:
				_ = conn.Close()
			case <-finished:
			}
		}()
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

	me := newRelayPeer(conn, claims.UserID, claims.SessionID)
	key := relayRouteKey{user: claims.UserID, session: sessionID}
	pairTimeout := wsRelayPairTimeout
	if strings.HasPrefix(sessionID, "assist_") {
		key = relayRouteKey{grant: desktopDone}
		pairTimeout = 45 * time.Second
	}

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
		timer := time.NewTimer(pairTimeout)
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
	toolSession := strings.HasPrefix(sessionID, "hl_")

	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			if toolSession && !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				if closeErr, ok := err.(*websocket.CloseError); ok {
					log.Printf("[ws-relay] tool connection closed session=%s role=%s code=%d", sessionID, role, closeErr.Code)
				} else {
					log.Printf("[ws-relay] tool read failed session=%s role=%s err=%v", sessionID, role, err)
				}
			}
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(wsRelayReadWait))
		sess.mu.Lock()
		sender, peer := sess.host, sess.controller
		if role == "controller" {
			sender, peer = peer, sender
		}
		sess.mu.Unlock()
		ok := sender == me && peer != nil && msgType == websocket.BinaryMessage && relaywire.Valid(data)
		if ok {
			if toolSession {
				ok = (data[0] == relaywire.Hello || data[0] == relaywire.Confirm || data[0] == relaywire.Control || data[0] == relaywire.Bulk || data[0] == relaywire.Ordered) && peer.enqueueOrdered(msgType, data, sender)
			} else {
				ok = peer.enqueueClass(msgType, data, sender, data[0], data[1])
			}
		}
		if !ok {
			if toolSession {
				var queued int64
				if peer != nil {
					queued = peer.queued.Load()
				}
				log.Printf("[ws-relay] tool forwarding failed session=%s role=%s peer_present=%t frame_type=%d frame_bytes=%d queued_bytes=%d",
					sessionID, role, peer != nil, msgType, len(data), queued)
			}
			return
		}
	}
}
