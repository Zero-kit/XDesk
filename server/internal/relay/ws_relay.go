package relay

import (
	"bytes"
	"fmt"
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
	wsRelayPooledReadMax = 256 << 10
)

var wsRelayReadBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

type relayMsg struct {
	msgType int
	data    []byte
	at      time.Time
	sender  *relayPeer
	buffer  *bytes.Buffer
}

func (m relayMsg) RelayVideoInfo() ([]byte, time.Time) { return m.data, m.at }

func (m relayMsg) release() {
	if m.buffer != nil && m.buffer.Cap() <= wsRelayPooledReadMax {
		m.buffer.Reset()
		wsRelayReadBuffers.Put(m.buffer)
	}
}

func readRelayMessage(conn *websocket.Conn) (relayMsg, error) {
	kind, reader, err := conn.NextReader()
	if err != nil {
		return relayMsg{}, err
	}
	buffer := wsRelayReadBuffers.Get().(*bytes.Buffer)
	if _, err := buffer.ReadFrom(reader); err != nil {
		relayMsg{buffer: buffer}.release()
		return relayMsg{}, err
	}
	msg := relayMsg{msgType: kind, data: buffer.Bytes(), buffer: buffer}
	// A small queued control packet should not pin an oversized video buffer.
	if buffer.Cap() > max(4096, 4*len(msg.data)) && buffer.Cap() <= wsRelayPooledReadMax {
		msg.data = bytes.Clone(msg.data)
		msg.release()
		msg.buffer = nil
	}
	return msg, nil
}

type relayPeer struct {
	conn          *websocket.Conn
	userID        string
	authSessionID string
	sessionID     string
	role          string
	connectionID  uint64
	openedAt      time.Time
	hiCh          chan relayMsg
	bulkCh        chan relayMsg
	videoCh       chan relayMsg
	video         stream.RelayVideoQueue[relayMsg]
	doneCh        chan struct{}
	queued        atomic.Int64
	once          sync.Once
	endOnce       sync.Once
}

var relayConnectionID atomic.Uint64

func newRelayPeer(conn *websocket.Conn, userID, authSessionID, sessionID, role string) *relayPeer {
	return &relayPeer{
		conn:          conn,
		userID:        userID,
		authSessionID: authSessionID,
		sessionID:     sessionID,
		role:          role,
		connectionID:  relayConnectionID.Add(1),
		openedAt:      time.Now(),
		hiCh:          make(chan relayMsg, wsRelayHiQueueCap),
		bulkCh:        make(chan relayMsg, wsRelayBulkQueueCap),
		videoCh:       make(chan relayMsg, wsRelayVideoQueueCap),
		video:         stream.RelayVideoQueue[relayMsg]{OnDiscard: relayMsg.release},
		doneCh:        make(chan struct{}),
	}
}

var traceRelayStats = os.Getenv("XDESK_RECOVERY_STATS") == "1"

// Record at most one cause per socket, before closing it and waking its reader.
func (p *relayPeer) logEnd(stage, reason string) {
	p.endOnce.Do(func() {
		if reason != "" {
			log.Printf("[ws-relay] connection ending session=%q role=%s conn=%d stage=%s reason=%s age_ms=%d queued_bytes=%d hi_depth=%d bulk_depth=%d video_depth=%d",
				p.sessionID, p.role, p.connectionID, stage, reason, time.Since(p.openedAt).Milliseconds(), p.queued.Load(), len(p.hiCh), len(p.bulkCh), len(p.videoCh))
		}
	})
}

func (p *relayPeer) close() {
	p.once.Do(func() {
		p.logEnd("", "")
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

// Enqueue methods return an empty string on success and a close reason on failure.
func (p *relayPeer) enqueueClass(msgType int, data []byte, sender *relayPeer, lane, flags byte) string {
	return p.enqueueClassMessage(relayMsg{msgType: msgType, data: data}, sender, lane, flags)
}

// Takes ownership of msg on every path, including rejection and queue drops.
func (p *relayPeer) enqueueClassMessage(msg relayMsg, sender *relayPeer, lane, flags byte) string {
	if p.isClosed() {
		msg.release()
		return "peer_closed"
	}
	if lane == relaywire.Video {
		msg.at, msg.sender = time.Now(), sender
		if refresh := p.video.PushClassified(p.videoCh, &p.queued, msg, flags&relaywire.Key != 0, flags&relaywire.Independent != 0, flags&relaywire.Disposable != 0); refresh != stream.RelayOK && sender != nil {
			sender.requestKeyframe(refresh)
		}
		if p.isClosed() {
			return "peer_closed"
		}
		return ""
	}

	if lane == relaywire.Ordered {
		return p.enqueueOrderedMessage(msg, sender)
	}
	targetCh := p.hiCh
	if lane == relaywire.Bulk {
		targetCh = p.bulkCh
	}
	n := int64(len(msg.data))
	if p.queued.Add(n) > wsRelayMaxQueued {
		p.queued.Add(-n)
		msg.release()
		return "queue_bytes_limit"
	}
	select {
	case <-p.doneCh:
		p.queued.Add(-n)
		msg.release()
		return "peer_closed"
	case targetCh <- msg:
		return ""
	default:
		p.queued.Add(-n)
		msg.release()
		if lane == relaywire.Bulk {
			return "bulk_queue_full"
		}
		return "high_queue_full"
	}
}

// Tool sessions and desktop file transfers must preserve packet order.
func (p *relayPeer) enqueueOrdered(msgType int, data []byte, sender *relayPeer) string {
	return p.enqueueOrderedMessage(relayMsg{msgType: msgType, data: data}, sender)
}

func (p *relayPeer) enqueueOrderedMessage(msg relayMsg, sender *relayPeer) (reason string) {
	defer func() {
		if reason != "" {
			msg.release()
		}
	}()
	if msg.msgType != websocket.BinaryMessage || len(msg.data) == 0 || len(msg.data) > wsRelayCtrlReadMax {
		return "invalid_ordered_frame"
	}
	if p.isClosed() {
		return "peer_closed"
	}
	if sender != nil && sender.isClosed() {
		return "sender_closed"
	}
	n := int64(len(msg.data))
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
			return ""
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
				return "sender_closed"
			case <-p.doneCh:
				return "peer_closed"
			case <-deadline.C:
				return "ordered_bytes_timeout"
			case <-retry.C:
				reserved = reserve()
			}
		}
	}
	select {
	case p.bulkCh <- msg:
		return ""
	case <-senderDone:
		reason = "sender_closed"
	case <-p.doneCh:
		reason = "peer_closed"
	case <-deadline.C:
		reason = "ordered_queue_timeout"
	}
	p.queued.Add(-n)
	return reason
}

func (p *relayPeer) writeMsg(msg relayMsg) bool {
	defer msg.release()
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
	return p.write("write_message", msg.msgType, msg.data)
}

func (p *relayPeer) write(stage string, kind int, data []byte) bool {
	_ = p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := p.conn.WriteMessage(kind, data); err != nil {
		p.logEnd(stage, stream.WSFailure(err))
		return false
	}
	return true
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
			if !p.write("write_ping", websocket.PingMessage, nil) {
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

func (s *wsRelaySession) closeBoth(reason string) {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		h := s.host
		c := s.controller
		s.mu.Unlock()
		if h != nil {
			h.logEnd("policy", reason)
			h.close()
		}
		if c != nil {
			c.logEnd("policy", reason)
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
			WriteBufferPool: &sync.Pool{},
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
		sess.closeBoth("auth_session_revoked")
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
		sess.closeBoth("user_sessions_revoked")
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
		if traceRelayStats && strings.HasPrefix(sessionID, "hl_") && len(sessionID) <= 128 {
			log.Printf("[ws-relay] upgrade rejected session=%q role=%s reason=unauthorized", sessionID, role)
		}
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
			if strings.HasPrefix(sessionID, "hl_") && len(sessionID) <= 128 {
				log.Printf("[ws-relay] upgrade rejected session=%q role=%s reason=invalid_relay_session", sessionID, role)
			}
			http.Error(w, `{"error":"invalid_relay_session"}`, http.StatusForbidden)
			return
		}
	}

	conn, err := r.upgrader.Upgrade(w, req, nil)
	if err != nil {
		if strings.HasPrefix(sessionID, "hl_") && len(sessionID) <= 128 {
			log.Printf("[ws-relay] upgrade rejected session=%q role=%s reason=websocket_upgrade_failed", sessionID, role)
		}
		return
	}
	me := newRelayPeer(conn, claims.UserID, claims.SessionID, sessionID, role)
	defer me.close()
	expiry := time.AfterFunc(time.Until(time.Unix(claims.ExpiresAt, 0)), func() {
		me.logEnd("policy", "token_expired")
		_ = conn.Close()
	})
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
				me.logEnd("pair", "request_ended_before_authorization")
				return
			case <-timer.C:
				me.logEnd("pair", "authorization_wait_timeout")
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
				me.logEnd("policy", "desktop_authorization_ended")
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

	go me.writeLoop()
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
		displaced.logEnd("pair", fmt.Sprintf("replaced_by_conn=%d", me.connectionID))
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
			sess.closeBoth("")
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
			me.logEnd("pair", "peer_wait_timeout")
			return
		case <-me.doneCh:
			timer.Stop()
			return
		case <-req.Context().Done():
			timer.Stop()
			me.logEnd("pair", "request_ended_before_peer_joined")
			return
		}
	}

	log.Printf("[ws-relay] paired session=%s role=%s user=%s conn=%d", sessionID, role, claims.UserID, me.connectionID)
	toolSession := strings.HasPrefix(sessionID, "hl_")

	for {
		msg, err := readRelayMessage(conn)
		if err != nil {
			reason := stream.WSFailure(err)
			if toolSession && websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				reason = "peer_sent_close"
			}
			me.logEnd("read", reason)
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(wsRelayReadWait))
		sess.mu.Lock()
		sender, peer := sess.host, sess.controller
		if role == "controller" {
			sender, peer = peer, sender
		}
		sess.mu.Unlock()
		msgType, data := msg.msgType, msg.data
		lane := -1
		var reason string
		switch {
		case sender != me:
			reason = "sender_replaced"
			msg.release()
		case peer == nil:
			reason = "peer_missing"
			msg.release()
		case msgType != websocket.BinaryMessage || !relaywire.Valid(data):
			reason = "invalid_frame"
			msg.release()
		default:
			lane = int(data[0])
			if !toolSession {
				reason = peer.enqueueClassMessage(msg, sender, data[0], data[1])
			} else {
				switch data[0] {
				case relaywire.Hello, relaywire.Confirm, relaywire.Control, relaywire.Bulk, relaywire.Ordered:
					reason = peer.enqueueOrderedMessage(msg, sender)
				default:
					reason = "invalid_tool_lane"
					msg.release()
				}
			}
		}
		if reason == "" {
			continue
		}
		var peerID uint64
		var peerQueued int64
		if peer != nil {
			peerID = peer.connectionID
			peerQueued = peer.queued.Load()
		}
		me.logEnd("forward", fmt.Sprintf("%s peer_conn=%d lane=%d frame_type=%d frame_bytes=%d peer_queued_bytes=%d",
			reason, peerID, lane, msgType, len(data), peerQueued))
		return
	}
}
