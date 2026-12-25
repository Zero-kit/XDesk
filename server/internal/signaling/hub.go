package signaling

import (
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

type Message struct {
	SyncRev         int64           `json:"sync_rev,omitempty"`
	Scope           string          `json:"scope,omitempty"`
	Type            string          `json:"type"`
	Purpose         string          `json:"purpose,omitempty"`
	ProtocolVersion int             `json:"protocol_version,omitempty"`
	From            string          `json:"from,omitempty"`
	To              string          `json:"to,omitempty"`
	SessionID       string          `json:"session_id,omitempty"`
	DeviceID        string          `json:"device_id,omitempty"`
	SourceDevice    string          `json:"source_device,omitempty"`
	Candidate       bool            `json:"candidate,omitempty"`
	CandidateFor    string          `json:"candidate_for,omitempty"`
	CandidatePeer   string          `json:"candidate_peer,omitempty"`
	DirectUpgrade   bool            `json:"direct_upgrade,omitempty"`
	Online          *bool           `json:"online,omitempty"`
	AllowRemote     *bool           `json:"allow_remote_control,omitempty"`
	Resolution      string          `json:"resolution,omitempty"`
	RefreshRate     int             `json:"refresh_rate,omitempty"`
	Codecs          string          `json:"codecs,omitempty"`
	LANIP           string          `json:"lan_ip,omitempty"`
	MACAddress      string          `json:"mac_address,omitempty"`
	Version         string          `json:"version,omitempty"`
	CPUPercent      *int            `json:"cpu_percent,omitempty"`
	MemPercent      *int            `json:"mem_percent,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
	Error           string          `json:"error,omitempty"`
}

type HostMetrics struct {
	sampledAt  time.Time
	CPUPercent *int
	MemPercent *int
}

type peer struct {
	id               string
	userID           string
	sessionID        string
	expires          time.Time
	role             string // "host" | "controller"
	deviceID         string
	mobileDeviceID   string
	sourceDevice     string
	remoteIP         string
	lastAuditSessID  string
	activeTargetID   string
	activeTargetName string
	activeMode       string
	activeSince      time.Time
	auditSessionID   string // protected by Hub.mu
	auditTargetID    string // protected by Hub.mu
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
	forward  map[forwardKey]*forwardRoute
	relays   map[forwardKey]*desktopRelayRoute
	metrics  map[string]HostMetrics
	previews map[string]*devicePreview
	power    map[string]pendingPower
	store    *store.Store
	authMgr  *auth.Manager
	upgrader websocket.Upgrader
}

func NewHub(st *store.Store, authMgr *auth.Manager) *Hub {
	return &Hub{
		rooms:    make(map[string]*userRoom),
		forward:  make(map[forwardKey]*forwardRoute),
		relays:   make(map[forwardKey]*desktopRelayRoute),
		metrics:  make(map[string]HostMetrics),
		previews: make(map[string]*devicePreview),
		power:    make(map[string]pendingPower),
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

func (h *Hub) OnlineMobileControllers(userID string) map[string]bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	online := make(map[string]bool)
	if room := h.rooms[userID]; room != nil {
		for _, p := range room.controllers {
			if p.mobileDeviceID != "" {
				online[p.mobileDeviceID] = true
			}
		}
	}
	return online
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

func (h *Hub) DisconnectHost(userID, deviceID string) {
	h.mu.RLock()
	var host *peer
	if room := h.rooms[userID]; room != nil {
		host = room.hosts[deviceID]
	}
	h.mu.RUnlock()
	if host != nil {
		_ = host.conn.Close()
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

func (h *Hub) BroadcastAccountSync(userID, scope string, revision int64) {
	h.broadcastToRoom(userID, Message{Type: "account.sync", Scope: scope, SyncRev: revision})
}

func (h *Hub) BroadcastUpdatePolicies(userID string) {
	h.broadcastToRoom(userID, Message{Type: "device.update_policy"})
}

func (h *Hub) BroadcastDeviceUpdate(userID, deviceID string) {
	dev, err := h.store.GetDevice(userID, deviceID)
	if err != nil {
		return
	}
	if !dev.AllowRemoteControl {
		h.revokeDesktopRelaysForDevice(userID, deviceID)
	}
	online := h.IsHostOnline(userID, deviceID)
	cpu, mem := h.GetHostMetrics(userID, deviceID)
	allow := dev.AllowRemoteControl
	if !allow {
		h.revokeDeviceForwards(userID, deviceID)
	}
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
	if role == "host" {
		if _, err := h.store.GetDevice(claims.UserID, deviceID); err != nil {
			http.Error(w, `{"error":"device_not_found"}`, http.StatusNotFound)
			return
		}
	}
	mobileDeviceID := ""
	if role == "controller" {
		mobileDeviceID = r.URL.Query().Get("mobile_device_id")
		if mobileDeviceID != "" {
			device, err := h.store.GetDevice(claims.UserID, mobileDeviceID)
			os, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(device.OS)), " ")
			if err != nil || os != "android" {
				http.Error(w, `{"error":"mobile_device_not_found"}`, http.StatusNotFound)
				return
			}
		}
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
			sourceDevice = sess.AuditDeviceName()
		}
		if sourceDevice == "" {
			sourceDevice = messages.Text("web_client", nil, "Web", messages.PreferEnglish(r.Header.Get("Accept-Language")))
		}
	}

	p := &peer{
		id:             peerID,
		userID:         claims.UserID,
		sessionID:      claims.SessionID,
		expires:        time.Unix(claims.ExpiresAt, 0),
		role:           role,
		deviceID:       deviceID,
		mobileDeviceID: mobileDeviceID,
		sourceDevice:   sourceDevice,
		remoteIP:       wsClientIP(r),
		conn:           conn,
		sendCh:         make(chan []byte, 64),
		done:           make(chan struct{}),
	}

	h.registerPeer(p)
	defer h.unregisterPeer(p)
	expiry := time.AfterFunc(time.Until(p.expires), func() { _ = conn.Close() })
	defer expiry.Stop()

	if role == "host" {
		if err := h.store.TouchDevice(claims.UserID, deviceID, "", 0, "", "", "", nil); err != nil {
			_ = conn.Close()
			return
		}
		h.BroadcastDeviceUpdate(claims.UserID, deviceID)
	} else if mobileDeviceID != "" {
		_ = h.store.TouchDeviceLastSeen(p.userID, mobileDeviceID)
		h.BroadcastDeviceUpdate(p.userID, mobileDeviceID)
	}

	welcome, _ := json.Marshal(Message{
		Type:            "ws.ready",
		ProtocolVersion: stream.ProtocolVersion,
		DirectUpgrade:   true,
		To:              p.id,
		DeviceID:        deviceID,
	})
	h.trySend(p, welcome)

	go h.writeLoop(p)
	h.readLoop(p)
}

func (h *Hub) registerPeer(p *peer) {
	h.mu.Lock()
	var old *peer
	room := h.rooms[p.userID]
	if room == nil {
		room = &userRoom{
			hosts:       make(map[string]*peer),
			controllers: make(map[string]*peer),
		}
		h.rooms[p.userID] = room
	}
	if p.role == "host" {
		old = room.hosts[p.deviceID]
		delete(h.metrics, p.userID+":"+p.deviceID)
		room.hosts[p.deviceID] = p
	} else {
		room.controllers[p.id] = p
	}
	h.mu.Unlock()
	if old != nil && old != p {
		_ = old.conn.Close()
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
	for key, route := range h.relays {
		if route.host == p || route.controller == p {
			h.closeDesktopRelayLocked(key)
		}
	}
	h.mu.Unlock()

	h.removeForwardRoutes(p)
	close(p.done)
	_ = p.conn.Close()

	if p.role == "host" {
		h.BroadcastDeviceUpdate(p.userID, p.deviceID)
	} else {
		if p.mobileDeviceID != "" {
			_ = h.store.TouchDeviceLastSeen(p.userID, p.mobileDeviceID)
			h.BroadcastDeviceUpdate(p.userID, p.mobileDeviceID)
		}
		h.logControllerDisconnect(p, "远程连接已断开")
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
				source, remoteIP := h.toolAuditSource(p, msg.SessionID)
				_ = h.store.AddAuditLog(store.AuditLog{
					UserID: p.userID, DeviceID: p.deviceID, DeviceName: dev.Name,
					Action: "session.tool", Detail: detail, SourceDevice: source, RemoteIP: remoteIP,
				})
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
		case "device.command.ack":
			h.completeDevicePower(p, msg)
		case "rtc.offer", "rtc.answer", "rtc.ice", "rtc.hangup", "host.disconnect", "relay.request", "quic.offer", "quic.answer", "port_forward.error", "port_forward.accepted", "port_forward.revoked", "port_forward.audit":
			h.relaySignaling(p, msg)
		case "ping":
			pong, _ := json.Marshal(Message{Type: "pong"})
			h.trySend(p, pong)
		}
	}
}

func (h *Hub) relaySignaling(sender *peer, msg Message) {
	if isForwardSignal(msg) {
		h.relayForward(sender, msg)
		return
	}
	if msg.To == "" {
		return
	}

	// Enforce single-direction remote control guard when a controller initiates or signals a host.
	isConnectReq := sender.role == "controller" && (msg.Type == "rtc.offer" || msg.Type == "relay.request" || msg.Type == "quic.offer")
	var targetDev store.Device
	if isConnectReq {
		msg.SourceDevice = sender.sourceDevice
		msg.CandidatePeer = ""
		if msg.Candidate {
			h.mu.RLock()
			if room := h.rooms[sender.userID]; room != nil && msg.CandidateFor != "" {
				for _, controller := range room.controllers {
					if controller != sender && controller.sessionID == sender.sessionID &&
						controller.auditSessionID == msg.CandidateFor && controller.auditTargetID == msg.To {
						msg.CandidatePeer = controller.id
						break
					}
				}
			}
			h.mu.RUnlock()
			if msg.CandidatePeer == "" {
				h.sendError(sender, msg.SessionID, "target_offline")
				return
			}
		}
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
	if msg.Type == "relay.request" && (!isConnectReq || target.role != "host" || !h.openDesktopRelay(sender, target, msg.SessionID)) {
		h.sendError(sender, msg.SessionID, "invalid_relay_session")
		return
	}

	if msg.Type == "host.disconnect" {
		h.mu.RLock()
		valid := sender.role == "host" && target.role == "controller" && msg.SessionID != "" &&
			target.auditSessionID == msg.SessionID && target.auditTargetID == sender.deviceID
		h.mu.RUnlock()
		if !valid {
			return
		}
		if msg.Purpose != "transport_cleanup" {
			if dev, err := h.store.GetDevice(sender.userID, sender.deviceID); err == nil {
				_ = h.store.AddAuditLog(store.AuditLog{UserID: sender.userID, DeviceID: dev.ID, DeviceName: dev.Name,
					SourceDevice: target.sourceDevice, RemoteIP: target.remoteIP, Action: "session.host_disconnect", Detail: "被控端主动断开远程连接"})
			}
		}
	}

	if isConnectReq {
		key := msg.SessionID
		if key == "" {
			key = msg.To + ":" + msg.Type
		}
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
		if sender.lastAuditSessID != key {
			if sender.activeTargetID != "" && sender.activeTargetID != targetDev.ID {
				h.logControllerDisconnect(sender, "切换目标断开")
			}
			sender.lastAuditSessID = key
			sender.activeTargetID = targetDev.ID
			sender.activeTargetName = targetDev.Name
			sender.activeSince = time.Now()
			if !msg.Candidate {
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
		}
		sender.activeMode = modeDesc
	} else if sender.role == "controller" && msg.Type == "rtc.hangup" &&
		sender.activeTargetID == msg.To && (msg.SessionID == "" || sender.lastAuditSessID == msg.SessionID) {
		h.logControllerDisconnect(sender, "主动断开远程连接")
	}

	if isConnectReq && msg.SessionID != "" {
		h.mu.Lock()
		sender.auditSessionID, sender.auditTargetID = msg.SessionID, targetDev.ID
		h.mu.Unlock()
	}
	if msg.Type == "rtc.hangup" || msg.Type == "host.disconnect" {
		h.endDesktopRelay(sender, target, msg.SessionID)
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
