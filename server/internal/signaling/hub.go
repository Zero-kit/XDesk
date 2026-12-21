package signaling

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/messages"
	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
)

func allowWSOrigin(r *http.Request) bool {
	return stream.AllowOrigin(r, r.Header.Get("Origin"))
}

const (
	previewCacheTTL    = 20 * time.Second
	previewWaitTimeout = 4500 * time.Millisecond
	previewMaxBytes    = 256 * 1024
)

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
	CPUPercent  *int            `json:"cpu_percent,omitempty"`
	MemPercent  *int            `json:"mem_percent,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	Error       string          `json:"error,omitempty"`
}

type HostMetrics struct {
	sampledAt  time.Time
	CPUPercent *int
	MemPercent *int
}

type devicePreview struct {
	data      []byte
	updatedAt time.Time
	lastReqAt time.Time
	waiters   []chan []byte
}

type peer struct {
	id               string
	userID           string
	sessionID        string
	role             string // "host" | "controller"
	deviceID         string
	sourceDevice     string
	remoteIP         string
	lastAuditSessID  string
	activeTargetID   string
	activeTargetName string
	activeMode       string
	activeSince      time.Time
	lastHBSig        string
	conn             *websocket.Conn
	sendCh           chan []byte
	done             chan struct{}
}

func wsClientIP(r *http.Request) string {
	return stream.ClientIP(r)
}

type userRoom struct {
	hosts       map[string]*peer // deviceID -> host peer
	controllers map[string]*peer // peerID -> controller peer
}

type Hub struct {
	mu       sync.RWMutex
	rooms    map[string]*userRoom
	metrics  map[string]HostMetrics
	previews map[string]*devicePreview
	store    *store.Store
	authMgr  *auth.Manager
	upgrader websocket.Upgrader
}

func NewHub(st *store.Store, authMgr *auth.Manager) *Hub {
	return &Hub{
		rooms:    make(map[string]*userRoom),
		metrics:  make(map[string]HostMetrics),
		previews: make(map[string]*devicePreview),
		store:    st,
		authMgr:  authMgr,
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

func validPercent(n *int) *int {
	if n == nil || *n < 0 || *n > 100 {
		return nil
	}
	return n
}

func percentSignature(n *int) int {
	if validPercent(n) == nil {
		return -1
	}
	return *n
}

func (h *Hub) GetHostMetrics(userID, deviceID string) (cpu, mem *int) {
	h.mu.RLock()
	m := h.metrics[userID+":"+deviceID]
	h.mu.RUnlock()
	// Hosts normally report every 20s. Expire after two missed reports plus jitter.
	if time.Since(m.sampledAt) > 45*time.Second {
		return nil, nil
	}
	return m.CPUPercent, m.MemPercent
}

// StorePreview saves an online host's latest JPEG thumbnail in memory (never SQLite)
// and wakes any in-flight preview requests waiting for a fresh frame.
func (h *Hub) StorePreview(userID, deviceID string, jpegData []byte) {
	if len(jpegData) == 0 || len(jpegData) > previewMaxBytes {
		return
	}
	cp := make([]byte, len(jpegData))
	copy(cp, jpegData)
	key := userID + ":" + deviceID

	h.mu.Lock()
	entry := h.previews[key]
	if entry == nil {
		entry = &devicePreview{}
		h.previews[key] = entry
	}
	entry.data = cp
	entry.updatedAt = time.Now()
	waiters := entry.waiters
	entry.waiters = nil
	h.mu.Unlock()

	for _, ch := range waiters {
		select {
		case ch <- cp:
		default:
		}
	}
}

// GetOrRequestPreview returns a cached JPEG thumbnail if fresh (<20s and !force),
// or asks the online host to capture a single frame on demand and waits briefly.
func (h *Hub) GetOrRequestPreview(ctx context.Context, userID, deviceID string, force bool) ([]byte, bool) {
	key := userID + ":" + deviceID
	now := time.Now()

	h.mu.Lock()
	room := h.rooms[userID]
	var hostPeer *peer
	if room != nil {
		hostPeer = room.hosts[deviceID]
	}
	if hostPeer == nil {
		h.mu.Unlock()
		return nil, false
	}
	entry := h.previews[key]
	if entry == nil {
		entry = &devicePreview{}
		h.previews[key] = entry
	}
	if !force && len(entry.data) > 0 && now.Sub(entry.updatedAt) < previewCacheTTL {
		out := entry.data
		h.mu.Unlock()
		return out, true
	}
	shouldReq := force || now.Sub(entry.lastReqAt) >= 5*time.Second
	if shouldReq {
		entry.lastReqAt = now
	}
	waitCh := make(chan []byte, 1)
	entry.waiters = append(entry.waiters, waitCh)
	fallback := entry.data
	h.mu.Unlock()

	if shouldReq {
		req, _ := json.Marshal(Message{Type: "device.preview.req", DeviceID: deviceID})
		h.trySend(hostPeer, req)
	}

	timer := time.NewTimer(previewWaitTimeout)
	defer timer.Stop()
	select {
	case data := <-waitCh:
		return data, len(data) > 0
	case <-timer.C:
		return fallback, len(fallback) > 0
	case <-ctx.Done():
		return nil, false
	}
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
	cpu, mem := h.GetHostMetrics(userID, deviceID)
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
		CPUPercent:  cpu,
		MemPercent:  mem,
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

// SendDeviceCommand sends a remote management command ("update", "restart", "shutdown")
// to an online host device. For "update", it also notifies controller sockets in the user room
// so the desktop Tauri shell owning targetDeviceID can trigger its built-in silent updater.
func (h *Hub) SendDeviceCommand(userID, targetDeviceID, action string) bool {
	payload, err := json.Marshal(map[string]string{"action": action})
	if err != nil {
		return false
	}
	msg := Message{
		Type:     "device.command",
		DeviceID: targetDeviceID,
		Payload:  payload,
	}
	out, err := json.Marshal(msg)
	if err != nil {
		return false
	}

	h.mu.RLock()
	room := h.rooms[userID]
	var hostPeer *peer
	if room != nil {
		hostPeer = room.hosts[targetDeviceID]
	}
	h.mu.RUnlock()

	if hostPeer == nil {
		return false
	}
	h.trySend(hostPeer, out)
	if action == "update" {
		h.broadcastToRoom(userID, msg)
	}
	return true
}

func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	claims, err := h.authMgr.VerifyRequestToken(r)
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

	sourceDevice := ""
	if role == "controller" && claims.SessionID != "" {
		if sess, serr := h.store.GetSession(claims.SessionID); serr == nil {
			sourceDevice = strings.TrimSpace(sess.DeviceName)
		}
		if sourceDevice == "" {
			sourceDevice = messages.Text("web_client", nil, "Web", messages.PreferEnglish(r.Header.Get("Accept-Language")))
		}
	}

	p := &peer{
		id:           peerID,
		userID:       claims.UserID,
		sessionID:    claims.SessionID,
		role:         role,
		deviceID:     deviceID,
		sourceDevice: sourceDevice,
		remoteIP:     wsClientIP(r),
		conn:         conn,
		sendCh:       make(chan []byte, 64),
		done:         make(chan struct{}),
	}

	h.registerPeer(p)
	defer h.unregisterPeer(p)

	if role == "host" {
		_ = h.store.TouchDevice(claims.UserID, deviceID, "", 0, "", "", "", nil)
		h.BroadcastDeviceUpdate(claims.UserID, deviceID)
	}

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
		delete(h.metrics, p.userID+":"+p.deviceID)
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
				key := p.userID + ":" + p.deviceID
				delete(h.metrics, key)
				delete(h.previews, key)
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
	} else {
		h.logControllerDisconnect(p, "远程连接已断开")
	}
}

func formatAuditDuration(d time.Duration) string {
	sec := int(d.Seconds())
	if sec < 1 {
		sec = 1
	}
	if sec < 60 {
		return fmt.Sprintf("%d 秒", sec)
	}
	min := sec / 60
	remSec := sec % 60
	if min < 60 {
		if remSec == 0 {
			return fmt.Sprintf("%d 分钟", min)
		}
		return fmt.Sprintf("%d 分 %d 秒", min, remSec)
	}
	hour := min / 60
	remMin := min % 60
	if remMin == 0 {
		return fmt.Sprintf("%d 小时", hour)
	}
	return fmt.Sprintf("%d 小时 %d 分", hour, remMin)
}

func (h *Hub) logControllerDisconnect(p *peer, reason string) {
	if p.role != "controller" || p.activeTargetID == "" || p.activeSince.IsZero() {
		return
	}
	dur := formatAuditDuration(time.Since(p.activeSince))
	detail := reason + " · 耗时 " + dur
	if p.activeMode != "" {
		detail = reason + " (" + p.activeMode + ") · 耗时 " + dur
	}
	_ = h.store.AddAuditLog(store.AuditLog{
		UserID:       p.userID,
		DeviceID:     p.activeTargetID,
		DeviceName:   p.activeTargetName,
		SourceDevice: p.sourceDevice,
		Action:       "session.disconnect",
		RemoteIP:     p.remoteIP,
		Detail:       detail,
	})
	p.activeTargetID = ""
	p.activeTargetName = ""
	p.activeMode = ""
	p.activeSince = time.Time{}
	p.lastAuditSessID = ""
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

// Accept only known events from the registered host. Never persist shell
// input, output, or user-supplied error strings in the audit trail.
var toolAuditDetails = map[string]string{
	"app.start": "已请求启动授权应用", "app.failed": "应用启动失败",
	"terminal.open":   "已打开远程终端（普通用户）",
	"terminal.close":  "远程终端已退出",
	"terminal.failed": "远程终端启动失败",
	"terminal.denied": "被控端拒绝远程终端",
	"files.denied":    "被控端拒绝文件管理",
	"files.active":    "已切换到文件管理",
	"terminal.active": "已切换到远程终端",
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
		case "tool.audit":
			if p.role != "host" || msg.SessionID == "" {
				continue
			}
			var event string
			if json.Unmarshal(msg.Payload, &event) != nil {
				continue
			}
			detail := toolAuditDetails[event]
			if detail == "" {
				continue
			}
			if dev, err := h.store.GetDevice(p.userID, p.deviceID); err == nil {
				_ = h.store.AddAuditLog(store.AuditLog{UserID: p.userID, DeviceID: p.deviceID, DeviceName: dev.Name, Action: "session.tool", Detail: detail, SourceDevice: dev.Name})
			}
		case "device.heartbeat":
			if p.role == "host" {
				lanIP := strings.TrimSpace(msg.LANIP)
				if net.ParseIP(lanIP) == nil {
					lanIP = ""
				}
				_ = h.store.TouchDevice(p.userID, p.deviceID, msg.Resolution, msg.RefreshRate, msg.Codecs, lanIP, msg.Version, msg.AllowRemote)
				h.mu.Lock()
				if room := h.rooms[p.userID]; room != nil && room.hosts[p.deviceID] == p {
					h.metrics[p.userID+":"+p.deviceID] = HostMetrics{sampledAt: time.Now(), CPUPercent: validPercent(msg.CPUPercent), MemPercent: validPercent(msg.MemPercent)}
				}
				h.mu.Unlock()

				allowSig := ""
				if msg.AllowRemote != nil {
					if *msg.AllowRemote {
						allowSig = "1"
					} else {
						allowSig = "0"
					}
				}
				hbSig := fmt.Sprintf("%s|%d|%s|%s|%s|%s|%d|%d", msg.Resolution, msg.RefreshRate, msg.Codecs, lanIP, msg.Version, allowSig, percentSignature(msg.CPUPercent), percentSignature(msg.MemPercent))
				if hbSig != p.lastHBSig {
					p.lastHBSig = hbSig
					h.BroadcastDeviceUpdate(p.userID, p.deviceID)
				}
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
			if sender.activeTargetID != "" && sender.activeTargetID != targetDev.ID {
				h.logControllerDisconnect(sender, "切换目标断开")
			}
			sender.lastAuditSessID = key
			modeDesc := "WebRTC"
			detailPrefix := "发起远程桌面连接"
			if msg.Type == "quic.offer" {
				modeDesc = "QUIC 直连"
			} else if msg.Type == "relay.request" {
				modeDesc = "WS 中转"
				var req struct {
					Mode string `json:"mode"`
				}
				if len(msg.Payload) > 0 && json.Unmarshal(msg.Payload, &req) == nil {
					switch strings.ToLower(strings.TrimSpace(req.Mode)) {
					case "workspace":
						modeDesc = "多屏与启动器"
						detailPrefix = "打开设备工作台"
					case "files":
						modeDesc = "文件管理"
						detailPrefix = "发起独立文件管理连接"
					case "terminal":
						modeDesc = "远程终端"
						detailPrefix = "发起远程终端连接"
					}
				}
			}
			sender.activeTargetID = targetDev.ID
			sender.activeTargetName = targetDev.Name
			sender.activeMode = modeDesc
			sender.activeSince = time.Now()
			_ = h.store.AddAuditLog(store.AuditLog{
				UserID:       sender.userID,
				DeviceID:     targetDev.ID,
				DeviceName:   targetDev.Name,
				SourceDevice: sender.sourceDevice,
				Action:       "session.connect",
				RemoteIP:     sender.remoteIP,
				Detail:       detailPrefix + " (" + modeDesc + ")",
			})
		}
	} else if sender.role == "controller" && msg.Type == "rtc.hangup" {
		h.logControllerDisconnect(sender, "主动断开远程连接")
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
