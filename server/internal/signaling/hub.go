package signaling

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func allowWSOrigin(r *http.Request) bool {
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

type Message struct {
	Type        string          `json:"type"`
	From        string          `json:"from,omitempty"`
	To          string          `json:"to,omitempty"`
	SessionID   string          `json:"session_id,omitempty"`
	DeviceID    string          `json:"device_id,omitempty"`
	Online      *bool           `json:"online,omitempty"`
	AllowRemote *bool           `json:"allow_remote_control,omitempty"`
	Resolution  string          `json:"resolution,omitempty"`
	RefreshRate int             `json:"refresh_rate,omitempty"`
	Codecs      string          `json:"codecs,omitempty"`
	LANIP       string          `json:"lan_ip,omitempty"`
	MACAddress  string          `json:"mac_address,omitempty"`
	Version     string          `json:"version,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	Error       string          `json:"error,omitempty"`
}

type peer struct {
	id              string
	userID          string
	sessionID       string
	role            string // "host" | "controller"
	deviceID        string
	remoteIP        string
	lastAuditSessID string
	conn            *websocket.Conn
	sendCh          chan []byte
	done            chan struct{}
}

func wsClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if first := strings.TrimSpace(strings.Split(xff, ",")[0]); first != "" {
			return first
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

type userRoom struct {
	hosts       map[string]*peer // deviceID -> host peer
	controllers map[string]*peer // peerID -> controller peer
}

type Hub struct {
	mu       sync.RWMutex
	rooms    map[string]*userRoom
	store    *store.Store
	authMgr  *auth.Manager
	upgrader websocket.Upgrader
}

func NewHub(st *store.Store, authMgr *auth.Manager) *Hub {
	return &Hub{
		rooms:   make(map[string]*userRoom),
		store:   st,
		authMgr: authMgr,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  8192,
			WriteBufferSize: 8192,
			CheckOrigin:     allowWSOrigin,
		},
	}
}

func (h *Hub) IsHostOnline(userID, deviceID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	room := h.rooms[userID]
	if room == nil {
		return false
	}
	_, ok := room.hosts[deviceID]
	return ok
}

// DisconnectSession closes all active signaling sockets belonging to the given session.
func (h *Hub) DisconnectSession(userID, sessionID string) {
	if sessionID == "" {
		return
	}
	var toClose []*websocket.Conn
	h.mu.RLock()
	if room := h.rooms[userID]; room != nil {
		for _, p := range room.hosts {
			if p.sessionID == sessionID {
				toClose = append(toClose, p.conn)
			}
		}
		for _, p := range room.controllers {
			if p.sessionID == sessionID {
				toClose = append(toClose, p.conn)
			}
		}
	}
	h.mu.RUnlock()
	for _, conn := range toClose {
		_ = conn.Close()
	}
}

// DisconnectUser closes all active signaling sockets for userID except keepSessionID (if non-empty).
func (h *Hub) DisconnectUser(userID, keepSessionID string) {
	var toClose []*websocket.Conn
	h.mu.RLock()
	if room := h.rooms[userID]; room != nil {
		for _, p := range room.hosts {
			if keepSessionID == "" || p.sessionID != keepSessionID {
				toClose = append(toClose, p.conn)
			}
		}
		for _, p := range room.controllers {
			if keepSessionID == "" || p.sessionID != keepSessionID {
				toClose = append(toClose, p.conn)
			}
		}
	}
	h.mu.RUnlock()
	for _, conn := range toClose {
		_ = conn.Close()
	}
}

func (h *Hub) Stats() (onlineHosts int, onlineControllers int) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, r := range h.rooms {
		onlineHosts += len(r.hosts)
		onlineControllers += len(r.controllers)
	}
	return
}

func (h *Hub) BroadcastDeviceUpdate(userID, deviceID string) {
	dev, err := h.store.GetDevice(userID, deviceID)
	if err != nil {
		return
	}
	online := h.IsHostOnline(userID, deviceID)
	allow := dev.AllowRemoteControl
	h.broadcastToRoom(userID, Message{
		Type:        "device.status",
		DeviceID:    deviceID,
		Online:      &online,
		AllowRemote: &allow,
		Resolution:  dev.Resolution,
		RefreshRate: dev.RefreshRate,
		Codecs:      dev.Codecs,
		LANIP:       dev.LANIP,
		Version:     dev.Version,
	})
}

// SendWakeToOnlineHosts forwards a Wake-on-LAN request to all online host agents of userID
// (excluding targetDeviceID) so a peer on the same LAN can broadcast the Magic Packet.
func (h *Hub) SendWakeToOnlineHosts(userID, targetDeviceID, mac string) int {
	out, err := json.Marshal(Message{
		Type:       "device.wake",
		DeviceID:   targetDeviceID,
		MACAddress: mac,
	})
	if err != nil {
		return 0
	}
	h.mu.RLock()
	room := h.rooms[userID]
	var targets []*peer
	if room != nil {
		for id, hostPeer := range room.hosts {
			if id != targetDeviceID {
				targets = append(targets, hostPeer)
			}
		}
	}
	h.mu.RUnlock()
	for _, t := range targets {
		h.trySend(t, out)
	}
	return len(targets)
}

func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	token := auth.ExtractBearer(r)
	if token == "" {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	claims, err := h.authMgr.VerifyToken(token)
	if err != nil {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	role := r.URL.Query().Get("role")
	if role != "host" && role != "controller" {
		role = "controller"
	}
	deviceID := r.URL.Query().Get("device_id")
	if role == "host" && deviceID == "" {
		http.Error(w, `{"error":"device_id required for host"}`, http.StatusBadRequest)
		return
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	peerID := auth.RandomID("peer")
	if role == "host" {
		peerID = deviceID
	}

	p := &peer{
		id:        peerID,
		userID:    claims.UserID,
		sessionID: claims.SessionID,
		role:      role,
		deviceID:  deviceID,
		remoteIP:  wsClientIP(r),
		conn:      conn,
		sendCh:    make(chan []byte, 64),
		done:      make(chan struct{}),
	}

	h.registerPeer(p)
	defer h.unregisterPeer(p)

	if role == "host" {
		_ = h.store.TouchDevice(claims.UserID, deviceID, "", 0, "", "", "", nil)
		h.BroadcastDeviceUpdate(claims.UserID, deviceID)
	}

	// Send initial peer welcome packet.
	welcome, _ := json.Marshal(Message{
		Type:     "ws.ready",
		To:       p.id,
		DeviceID: deviceID,
	})
	h.trySend(p, welcome)

	go h.writeLoop(p)
	h.readLoop(p)
}

func (h *Hub) registerPeer(p *peer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	room := h.rooms[p.userID]
	if room == nil {
		room = &userRoom{
			hosts:       make(map[string]*peer),
			controllers: make(map[string]*peer),
		}
		h.rooms[p.userID] = room
	}
	if p.role == "host" {
		if old := room.hosts[p.deviceID]; old != nil && old != p {
			_ = old.conn.Close()
		}
		room.hosts[p.deviceID] = p
	} else {
		room.controllers[p.id] = p
	}
}

func (h *Hub) unregisterPeer(p *peer) {
	h.mu.Lock()
	room := h.rooms[p.userID]
	if room != nil {
		if p.role == "host" {
			if cur := room.hosts[p.deviceID]; cur == p {
				delete(room.hosts, p.deviceID)
			}
		} else {
			delete(room.controllers, p.id)
		}
		if len(room.hosts) == 0 && len(room.controllers) == 0 {
			delete(h.rooms, p.userID)
		}
	}
	h.mu.Unlock()

	close(p.done)
	_ = p.conn.Close()

	if p.role == "host" {
		h.BroadcastDeviceUpdate(p.userID, p.deviceID)
	}
}

func (h *Hub) writeLoop(p *peer) {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	defer p.conn.Close()
	for {
		select {
		case <-p.done:
			return
		case msg := <-p.sendCh:
			_ = p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := p.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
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

func (h *Hub) readLoop(p *peer) {
	p.conn.SetReadLimit(512 * 1024)
	_ = p.conn.SetReadDeadline(time.Now().Add(65 * time.Second))
	p.conn.SetPongHandler(func(string) error {
		_ = p.conn.SetReadDeadline(time.Now().Add(65 * time.Second))
		return nil
	})

	for {
		_, data, err := p.conn.ReadMessage()
		if err != nil {
			return
		}
		_ = p.conn.SetReadDeadline(time.Now().Add(65 * time.Second))

		var msg Message
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}

		switch msg.Type {
		case "device.heartbeat":
			if p.role == "host" {
				lanIP := strings.TrimSpace(msg.LANIP)
				if net.ParseIP(lanIP) == nil {
					lanIP = ""
				}
				_ = h.store.TouchDevice(p.userID, p.deviceID, msg.Resolution, msg.RefreshRate, msg.Codecs, lanIP, msg.Version, msg.AllowRemote)
				h.BroadcastDeviceUpdate(p.userID, p.deviceID)
			}
		case "rtc.offer", "rtc.answer", "rtc.ice", "rtc.hangup", "relay.request", "quic.offer", "quic.answer":
			h.relaySignaling(p, msg)
		case "ping":
			pong, _ := json.Marshal(Message{Type: "pong"})
			h.trySend(p, pong)
		}
	}
}

func (h *Hub) relaySignaling(sender *peer, msg Message) {
	if msg.To == "" {
		return
	}

	// Enforce single-direction remote control guard when a controller initiates or signals a host.
	isConnectReq := sender.role == "controller" && (msg.Type == "rtc.offer" || msg.Type == "relay.request" || msg.Type == "quic.offer")
	var targetDev store.Device
	if isConnectReq {
		dev, err := h.store.GetDevice(sender.userID, msg.To)
		if err != nil {
			h.sendError(sender, msg.SessionID, "device_not_found")
			return
		}
		if !dev.AllowRemoteControl {
			h.sendError(sender, msg.SessionID, "host_remote_control_disabled")
			return
		}
		targetDev = dev
	}

	h.mu.RLock()
	room := h.rooms[sender.userID]
	var target *peer
	if room != nil {
		if hPeer := room.hosts[msg.To]; hPeer != nil {
			target = hPeer
		} else if cPeer := room.controllers[msg.To]; cPeer != nil {
			target = cPeer
		}
	}
	h.mu.RUnlock()

	if target == nil {
		if isConnectReq {
			h.sendError(sender, msg.SessionID, "target_offline")
		}
		return
	}

	if isConnectReq {
		key := msg.SessionID
		if key == "" {
			key = msg.To + ":" + msg.Type
		}
		if sender.lastAuditSessID != key {
			sender.lastAuditSessID = key
			modeDesc := "WebRTC"
			if msg.Type == "quic.offer" {
				modeDesc = "QUIC 直连"
			} else if msg.Type == "relay.request" {
				modeDesc = "WS 中转"
			}
			_ = h.store.AddAuditLog(store.AuditLog{
				UserID:     sender.userID,
				DeviceID:   targetDev.ID,
				DeviceName: targetDev.Name,
				Action:     "session.connect",
				RemoteIP:   sender.remoteIP,
				Detail:     "发起远程桌面连接 (" + modeDesc + ")",
			})
		}
	}

	msg.From = sender.id
	out, err := json.Marshal(msg)
	if err != nil {
		log.Printf("marshal relay error: %v", err)
		return
	}
	h.trySend(target, out)
}

func (h *Hub) sendError(p *peer, sessionID, code string) {
	out, _ := json.Marshal(Message{
		Type:      "rtc.error",
		SessionID: sessionID,
		Error:     code,
	})
	h.trySend(p, out)
}

func (h *Hub) broadcastToRoom(userID string, msg Message) {
	out, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.mu.RLock()
	room := h.rooms[userID]
	if room == nil {
		h.mu.RUnlock()
		return
	}
	targets := make([]*peer, 0, len(room.controllers))
	for _, c := range room.controllers {
		targets = append(targets, c)
	}
	h.mu.RUnlock()

	for _, c := range targets {
		h.trySend(c, out)
	}
}

func (h *Hub) trySend(p *peer, payload []byte) {
	select {
	case <-p.done:
		return
	default:
	}
	select {
	case p.sendCh <- payload:
	default:
	}
}
