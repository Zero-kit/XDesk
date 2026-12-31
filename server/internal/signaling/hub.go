package signaling

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/golang-lru/v2/simplelru"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/messages"
	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
)

func allowWSOrigin(r *http.Request) bool {
	return stream.AllowOrigin(r, r.Header.Get("Origin"))
}

type Message struct {
	SyncRev        int64  `json:"sync_rev,omitempty"`
	Scope          string `json:"scope,omitempty"`
	QUICResume     bool   `json:"quic_resume,omitempty"`
	ResumedSession string `json:"resumed_session_id,omitempty"`
	Type           string `json:"type"`
	Purpose        string `json:"purpose,omitempty"`

	From               string          `json:"from,omitempty"`
	To                 string          `json:"to,omitempty"`
	SessionID          string          `json:"session_id,omitempty"`
	SuccessorSessionID string          `json:"successor_session_id,omitempty"`
	DeviceID           string          `json:"device_id,omitempty"`
	SourceDevice       string          `json:"source_device,omitempty"`
	Candidate          bool            `json:"candidate,omitempty"`
	CandidateFor       string          `json:"candidate_for,omitempty"`
	CandidatePeer      string          `json:"candidate_peer,omitempty"`
	Online             *bool           `json:"online,omitempty"`
	PrivacyActive      *bool           `json:"privacy_active,omitempty"`
	AllowRemote        *bool           `json:"allow_remote_control,omitempty"`
	Resolution         string          `json:"resolution,omitempty"`
	RefreshRate        int             `json:"refresh_rate,omitempty"`
	Codecs             *string         `json:"codecs,omitempty"`
	LANIP              string          `json:"lan_ip,omitempty"`
	MACAddress         string          `json:"mac_address,omitempty"`
	Version            string          `json:"version,omitempty"`
	CPUPercent         *int            `json:"cpu_percent,omitempty"`
	MemPercent         *int            `json:"mem_percent,omitempty"`
	Payload            json.RawMessage `json:"payload,omitempty"`
	Error              string          `json:"error,omitempty"`
}

type HostMetrics struct {
	sampledAt  time.Time
	CPUPercent *int
	MemPercent *int
}

type peer struct {
	id                string
	userID            string
	sessionID         string
	expires           time.Time
	role              string // "host" | "controller"
	deviceID          string
	mobileDeviceID    string
	mobileHost        bool
	assistance        bool
	filesAvailable    *bool
	terminalAvailable *bool
	privacyActive     bool // protected by Hub.mu, only valid for this host connection
	sourceDevice      string
	remoteIP          string
	// Route identity and audit ownership are protected by Hub.mu.
	auditSessionID string
	auditTargetID  string
	activeMode     string
	activeAudit    *controllerAudit
	candidateOf    *controllerAudit
	quicHost       *peer
	resumeUntil    time.Time
	quicResume     bool
	revokedBy      string // server-side shutdown reason, protected by Hub.mu
	writeFailed    atomic.Bool
	conn           *websocket.Conn
	sendCh         chan []byte
	done           chan struct{}
	stopOnce       sync.Once
}

func (p *peer) stop() {
	p.stopOnce.Do(func() {
		if p.done != nil {
			close(p.done)
		}
		if p.conn != nil {
			// A TLS shutdown can write to the socket. Never wait for it
			// while a caller holds the room lock.
			go func() { _ = p.conn.Close() }()
		}
	})
}

func wsClientIP(r *http.Request) string {
	return stream.ClientIP(r)
}

type userRoom struct {
	hosts       map[string]*peer // deviceID -> host peer
	controllers map[string]*peer // peerID -> controller peer
	pairings    map[string]pendingPairing
}

type Hub struct {
	mu            sync.RWMutex
	rooms         map[string]*userRoom
	forward       map[forwardKey]*forwardRoute
	relays        map[forwardKey]*desktopRelayRoute
	invites       map[[32]byte]assistanceInvite
	assists       map[string]*desktopRelayRoute
	metrics       map[string]HostMetrics
	previews      map[string]*devicePreview
	previewFrames *simplelru.LRU[string, *devicePreview]
	power         map[string]pendingPower
	wake          map[string]*pendingWake
	store         *store.Store
	authMgr       *auth.Manager
	upgrader      websocket.Upgrader
}

func NewHub(st *store.Store, authMgr *auth.Manager) *Hub {
	return &Hub{
		rooms:    make(map[string]*userRoom),
		forward:  make(map[forwardKey]*forwardRoute),
		relays:   make(map[forwardKey]*desktopRelayRoute),
		invites:  make(map[[32]byte]assistanceInvite),
		assists:  make(map[string]*desktopRelayRoute),
		metrics:  make(map[string]HostMetrics),
		previews: make(map[string]*devicePreview),
		power:    make(map[string]pendingPower),
		wake:     make(map[string]*pendingWake),
		store:    st,
		authMgr:  authMgr,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  8192,
			WriteBufferSize: 8192,
			CheckOrigin:     allowWSOrigin,
		},
	}
}

func (h *Hub) HostPresence(userID, deviceID string) (online, privacyActive bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.rooms[userID].hostPresence(deviceID)
}

// ApplyHostPresence reads a single snapshot. Never persist the optional tool
// hints or carry them across disconnects and host replacements.
func (h *Hub) ApplyHostPresence(userID string, device *store.Device) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	room := h.rooms[userID]
	device.Online, device.PrivacyActive = room.hostPresence(device.ID)
	device.FilesAvailable, device.TerminalAvailable = nil, nil
	if device.Online {
		p := room.hosts[device.ID]
		device.FilesAvailable, device.TerminalAvailable = p.filesAvailable, p.terminalAvailable
	}
}

func toolHint(values []string) *bool {
	if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
		return nil
	}
	enabled := values[0] == "true"
	return &enabled
}

func (room *userRoom) hostPresence(deviceID string) (online, privacyActive bool) {
	if room == nil || room.hosts[deviceID] == nil {
		return false, false
	}
	return true, room.hosts[deviceID].privacyActive
}

func (h *Hub) updatePrivacy(p *peer, msg Message) bool {
	if p.role != "host" || msg.PrivacyActive == nil || (msg.DeviceID != "" && msg.DeviceID != p.deviceID) {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	room := h.rooms[p.userID]
	if room == nil || room.hosts[p.deviceID] != p || p.privacyActive == *msg.PrivacyActive {
		return false
	}
	p.privacyActive = *msg.PrivacyActive
	if p.privacyActive {
		h.clearPreviewLocked(p.userID + ":" + p.deviceID)
	}
	return true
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

type heartbeatSignature struct {
	resolution, codecs, lanIP, version string
	refreshRate, cpu, memory           int
	codecsReported                     bool
}

func heartbeatStatus(msg Message, lanIP string) heartbeatSignature {
	status := heartbeatSignature{
		resolution: msg.Resolution, refreshRate: msg.RefreshRate, lanIP: lanIP,
		version: strings.TrimSpace(msg.Version), cpu: percentSignature(msg.CPUPercent),
		memory: percentSignature(msg.MemPercent), codecsReported: msg.Codecs != nil,
	}
	if msg.Codecs != nil {
		status.codecs = *msg.Codecs
	}
	return status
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
	var toClose []*peer
	h.mu.RLock()
	if room := h.rooms[userID]; room != nil {
		for _, p := range room.hosts {
			if p.sessionID == sessionID {
				toClose = append(toClose, p)
			}
		}
		for _, p := range room.controllers {
			if p.sessionID == sessionID {
				toClose = append(toClose, p)
			}
		}
	}
	h.mu.RUnlock()
	for _, p := range toClose {
		h.revokeSignalPeer(p)
	}
}

func (h *Hub) DisconnectHost(userID, deviceID string) {
	h.mu.Lock()
	var host *peer
	if room := h.rooms[userID]; room != nil {
		host = room.hosts[deviceID]
		// The socket reader can retire the grant before BroadcastDeviceUpdate.
		if host != nil {
			host.revokedBy = "device_revoked"
		}
	}
	h.mu.Unlock()
	if host != nil {
		_ = host.conn.Close()
	}
}

// DisconnectUser closes all active signaling sockets for userID except keepSessionID (if non-empty).
func (h *Hub) DisconnectUser(userID, keepSessionID string) {
	var toClose []*peer
	h.mu.RLock()
	if room := h.rooms[userID]; room != nil {
		for _, p := range room.hosts {
			if keepSessionID == "" || p.sessionID != keepSessionID {
				toClose = append(toClose, p)
			}
		}
		for _, p := range room.controllers {
			if keepSessionID == "" || p.sessionID != keepSessionID {
				toClose = append(toClose, p)
			}
		}
	}
	h.mu.RUnlock()
	for _, p := range toClose {
		h.revokeSignalPeer(p)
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
	cpu, mem := h.GetHostMetrics(userID, deviceID)
	allow := dev.AllowRemoteControl
	if !allow {
		h.revokeDeviceForwards(userID, deviceID)
	}
	h.broadcastToRoom(userID, Message{
		Type:        "device.status",
		DeviceID:    deviceID,
		AllowRemote: &allow,
		Resolution:  dev.Resolution,
		RefreshRate: dev.RefreshRate,
		Codecs:      &dev.Codecs,
		LANIP:       dev.LANIP,
		Version:     dev.Version,
		CPUPercent:  cpu,
		MemPercent:  mem,
	})
}

func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	role := query.Get("role")
	if len(query["role"]) != 1 || (role != "host" && role != "controller") {
		http.Error(w, `{"error":"invalid_role"}`, http.StatusBadRequest)
		return
	}
	deviceID := query.Get("device_id")
	if role == "host" && (len(query["device_id"]) != 1 || deviceID == "") {
		http.Error(w, `{"error":"device_id required for host"}`, http.StatusBadRequest)
		return
	}
	claims, err := h.authMgr.VerifyRequestToken(r, role)
	if err != nil || (role == "host" && deviceID != claims.HostDeviceID) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	mobileHost := false
	if role == "host" {
		// Old hosts cannot verify a new controller through the account.
		// Reject them before presence, previews or relay routing are enabled.
		if len(query["account_access"]) != 1 || query.Get("account_access") != "1" {
			http.Error(w, `{"error":"host_upgrade_required"}`, http.StatusUpgradeRequired)
			return
		}
		device, err := h.store.GetDevice(claims.UserID, deviceID)
		if err != nil {
			http.Error(w, `{"error":"device_not_found"}`, http.StatusNotFound)
			return
		}
		os, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(device.OS)), " ")
		mobileHost = os == "android" || os == "ios" || os == "ipados"
	}
	mobileDeviceID := ""
	if role == "controller" {
		mobileDeviceID = query.Get("mobile_device_id")
		if mobileDeviceID != "" {
			device, err := h.store.GetDevice(claims.UserID, mobileDeviceID)
			os, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(device.OS)), " ")
			if err != nil || os != "android" {
				http.Error(w, `{"error":"mobile_device_not_found"}`, http.StatusNotFound)
				return
			}
		}
	}

	quicResume := role == "controller" && mobileDeviceID == "" && query.Get("quic_resume") == "1" &&
		!query.Has("ticket") && query.Get("assistance") != "1"
	resumePeer, resumeSession := query.Get("resume_peer"), query.Get("resume_session")
	resuming := resumePeer != "" || resumeSession != ""
	if resuming && (!quicResume || resumePeer == "" || resumeSession == "") {
		http.Error(w, `{"error":"invalid_resume"}`, http.StatusBadRequest)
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
			sourceDevice = sess.DeviceName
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
		mobileHost:     mobileHost,
		assistance:     query.Get("assistance") == "1",
		sourceDevice:   sourceDevice,
		remoteIP:       wsClientIP(r),
		quicResume:     quicResume,
		conn:           conn,
		sendCh:         make(chan []byte, 64),
		done:           make(chan struct{}),
	}

	if role == "host" && !mobileHost {
		p.filesAvailable = toolHint(query["files"])
		p.terminalAvailable = toolHint(query["terminal"])
	}

	if resuming && !h.resumeQUICSignal(p, resumePeer, resumeSession) {
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, ""), time.Now().Add(time.Second))
		_ = conn.Close()
		return
	}
	if !resuming {
		// Queue the greeting before registration can enqueue a device update.
		welcome, _ := json.Marshal(Message{Type: "ws.ready", To: p.id, DeviceID: deviceID, QUICResume: quicResume})
		h.trySend(p, welcome)
		h.registerPeer(p)
	}
	parked := false
	var readErr error
	defer func() {
		if !parked {
			h.unregisterPeer(p, readErr)
		}
	}()
	if quicResume {
		if _, err := h.authMgr.VerifyRequestToken(r, role); err != nil {
			p.stop()
			return
		}
	}
	// Close the race between checking the credential and publishing this peer.
	if role == "host" && !h.store.HostGrantActive(claims.UserID, deviceID, claims.SessionID) {
		_ = conn.Close()
		return
	}
	expiry := time.AfterFunc(time.Until(p.expires), p.stop)
	defer expiry.Stop()

	if role == "host" {
		if err := h.store.TouchDevice(claims.UserID, deviceID, "", 0, nil, "", "", nil); err != nil {
			_ = conn.Close()
			return
		}
		h.BroadcastDeviceUpdate(claims.UserID, deviceID)
	} else if mobileDeviceID != "" {
		_ = h.store.TouchDeviceLastSeen(p.userID, mobileDeviceID)
		h.BroadcastDeviceUpdate(p.userID, mobileDeviceID)
	}

	go h.writeLoop(p)
	readErr = h.readLoop(p)
	parked = h.parkQUICSignal(p, readErr)
}

func (h *Hub) registerPeer(p *peer) {
	h.mu.Lock()
	var old *websocket.Conn
	var ended endedTools
	room := h.rooms[p.userID]
	if room == nil {
		room = &userRoom{
			hosts:       make(map[string]*peer),
			controllers: make(map[string]*peer),
		}
		h.rooms[p.userID] = room
	}
	if p.role == "host" {
		if previous := room.hosts[p.deviceID]; previous != nil && previous != p {
			// Retire the old generation before the replacement can receive
			// any offers. The old socket's read loop may exit much later.
			ended = h.closePeerRelaysLocked(previous)
			old = previous.conn
		}
		key := p.userID + ":" + p.deviceID
		delete(h.metrics, key)
		h.clearPreviewLocked(key)
		room.hosts[p.deviceID] = p
	} else {
		room.controllers[p.id] = p
	}
	h.mu.Unlock()
	if old != nil {
		_ = old.Close()
		ended.log("host", "signal_replaced")
	}
}

func (h *Hub) unregisterPeer(p *peer, readErr error) {
	removedHost := false
	var lastHeartbeat time.Time
	h.mu.Lock()
	room := h.rooms[p.userID]
	if room != nil {
		if p.role == "host" {
			if cur := room.hosts[p.deviceID]; cur == p {
				removedHost = true
				delete(room.hosts, p.deviceID)
				key := p.userID + ":" + p.deviceID
				lastHeartbeat = h.metrics[key].sampledAt
				delete(h.metrics, key)
				h.clearPreviewLocked(key)
			}
		} else if room.controllers[p.id] == p {
			delete(room.controllers, p.id)
		}
		if len(room.hosts) == 0 && len(room.controllers) == 0 {
			delete(h.rooms, p.userID)
		}
	}
	h.retireQUICSignalLocked(p)
	ended := h.closePeerRelaysLocked(p)
	revocation := p.revokedBy
	h.mu.Unlock()

	h.removeForwardRoutes(p)
	p.stop()
	if revocation != "" {
		ended.log("server", revocation)
	} else if len(ended) > 0 {
		ended.log(p.role, p.signalEndReason(readErr))
	}

	if p.role == "host" {
		if removedHost {
			if !lastHeartbeat.IsZero() {
				_ = h.store.RecordLastHeartbeat(p.userID, p.deviceID, lastHeartbeat)
			}
			h.BroadcastDeviceUpdate(p.userID, p.deviceID)
		}
	} else {
		if p.mobileDeviceID != "" {
			_ = h.store.TouchDeviceLastSeen(p.userID, p.mobileDeviceID)
			h.BroadcastDeviceUpdate(p.userID, p.mobileDeviceID)
		}
		h.logControllerDisconnect(p, "远程连接已断开")
	}
}

func (p *peer) signalEndReason(err error) string {
	if !p.expires.IsZero() && !time.Now().Before(p.expires) {
		return "signal_expired"
	}
	if p.writeFailed.Load() {
		return "signal_write_failed"
	}
	if detail := stream.WSFailure(err); detail != "" {
		return "signal_read_" + strings.ReplaceAll(detail, "=", "_")
	}
	return "signal_closed"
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
				p.writeFailed.Store(stream.WSFailure(err) != "")
				return
			}
		case <-ticker.C:
			_ = p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := p.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				p.writeFailed.Store(stream.WSFailure(err) != "")
				return
			}
		}
	}
}

func (h *Hub) readLoop(p *peer) error {
	var lastStatus heartbeatSignature
	statusSent := false
	p.conn.SetReadLimit(512 * 1024)
	_ = p.conn.SetReadDeadline(time.Now().Add(65 * time.Second))
	p.conn.SetPongHandler(func(string) error {
		_ = p.conn.SetReadDeadline(time.Now().Add(65 * time.Second))
		return nil
	})

	for {
		_, data, err := p.conn.ReadMessage()
		if err != nil {
			return err
		}
		select {
		case <-p.done:
			return net.ErrClosed
		default:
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
		case "device.privacy":
			if h.updatePrivacy(p, msg) {
				h.BroadcastDeviceUpdate(p.userID, p.deviceID)
			}
		case "device.heartbeat":
			if p.role == "host" {
				// Only the account owner can change remote-control permission.
				lanIP := strings.TrimSpace(msg.LANIP)
				if net.ParseIP(lanIP) == nil {
					lanIP = ""
				}
				received := time.Now()
				err := h.store.TouchDeviceHeartbeat(p.userID, p.deviceID, msg.Resolution, msg.RefreshRate, msg.Codecs, lanIP, msg.Version)
				h.mu.Lock()
				if room := h.rooms[p.userID]; room != nil && room.hosts[p.deviceID] == p {
					h.metrics[p.userID+":"+p.deviceID] = HostMetrics{sampledAt: received, CPUPercent: validPercent(msg.CPUPercent), MemPercent: validPercent(msg.MemPercent)}
				}
				h.mu.Unlock()

				status := heartbeatStatus(msg, lanIP)
				if err != nil {
					statusSent = false
				} else if !statusSent || status != lastStatus {
					lastStatus = status
					statusSent = true
					h.BroadcastDeviceUpdate(p.userID, p.deviceID)
				}
			}
		case "device.wake.ack":
			h.completeWake(p, msg)
		case "device.command.ack":
			h.completeDevicePower(p, msg)
		case "account.pair.response":
			h.completeAccountPairing(p, msg)
		case "rtc.offer", "rtc.answer", "rtc.ice", "rtc.hangup", "host.disconnect", "relay.request", "quic.offer", "quic.answer", "port_forward.error", "port_forward.accepted", "port_forward.revoked", "port_forward.audit":
			h.relaySignaling(p, msg)
		case "ping":
			pong, _ := json.Marshal(Message{Type: "pong"})
			p.enqueue(pong)
		}
	}
}

func (h *Hub) relaySignaling(sender *peer, msg Message) {
	if strings.HasPrefix(strings.TrimSpace(msg.SessionID), "assist_") {
		h.relayAssistance(sender, msg)
		return
	}
	if isForwardSignal(msg) {
		h.relayForward(sender, msg)
		return
	}
	if msg.To == "" {
		return
	}

	// Enforce single-direction remote control guard when a controller initiates or signals a host.
	isConnectReq := msg.Type == "rtc.offer" || msg.Type == "relay.request" || msg.Type == "quic.offer"
	var targetDev store.Device
	if isConnectReq {
		if sender.role != "controller" || msg.SessionID == "" {
			h.sendError(sender, msg.SessionID, "invalid_relay_session")
			return
		}
		msg.SourceDevice = sender.sourceDevice
		msg.CandidatePeer = ""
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

	// A controller can still hang up after the host's signaling socket
	// disappeared. Retire that audit even if there is no host to notify.
	if sender.role == "controller" && msg.Type == "rtc.hangup" {
		if target == nil {
			msg.SuccessorSessionID = ""
		}
		h.trackControllerHangup(sender, msg)
	}
	if target == nil {
		if isConnectReq {
			h.sendError(sender, msg.SessionID, "target_offline")
		}
		return
	}
	if isConnectReq && target.role != "host" {
		h.sendError(sender, msg.SessionID, "invalid_relay_session")
		return
	}

	if msg.Type == "quic.answer" && sender.role == "host" && target.quicResume {
		h.mu.Lock()
		room := h.rooms[sender.userID]
		if room != nil && room.hosts[sender.deviceID] == sender && room.controllers[target.id] == target &&
			target.auditTargetID == sender.deviceID && target.auditSessionID == msg.SessionID && target.activeMode == "QUIC 直连" {
			target.quicHost = sender
		}
		h.mu.Unlock()
	}
	if msg.Type == "host.disconnect" || (sender.role == "host" && msg.Type == "rtc.hangup") {
		h.mu.Lock()
		room := h.rooms[sender.userID]
		valid := sender.role == "host" && target.role == "controller" && room != nil &&
			room.hosts[sender.deviceID] == sender && room.controllers[target.id] == target && msg.SessionID != "" &&
			target.auditSessionID == msg.SessionID && target.auditTargetID == sender.deviceID
		var ended endedTools
		if valid {
			target.quicHost = nil
			ended = h.closePeerRelaysLocked(target)
		}
		if valid && target.candidateOf != nil {
			// The host has retired this probe. A late hangup from its
			// parent must no longer be able to transfer ownership to it.
			target.finishAudit("")
		}
		h.mu.Unlock()
		if !valid {
			return
		}
		ended.log("host", msg.Type)
		if msg.Type == "host.disconnect" && msg.Purpose != "transport_cleanup" {
			if dev, err := h.store.GetDevice(sender.userID, sender.deviceID); err == nil {
				_ = h.store.AddAuditLog(store.AuditLog{UserID: sender.userID, DeviceID: dev.ID, DeviceName: dev.Name,
					SourceDevice: target.sourceDevice, RemoteIP: target.remoteIP, Action: "session.host_disconnect", Detail: "被控端主动断开远程连接"})
			}
		}
	}

	if isConnectReq {
		if code := h.trackControllerConnect(sender, target, targetDev, &msg); code != "" {
			h.sendError(sender, msg.SessionID, code)
			return
		}
	}
	// The successor ID is only meaningful to the signaling hub.
	msg.SuccessorSessionID = ""
	msg.From = sender.id
	out, err := json.Marshal(msg)
	if err != nil {
		log.Printf("marshal relay error: %v", err)
		return
	}
	if !h.trySend(target, out) {
		switch msg.Type {
		case "rtc.offer", "rtc.answer", "relay.request", "quic.offer", "quic.answer":
			h.sendError(sender, msg.SessionID, "target_offline")
		}
	}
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
	h.mu.RLock()
	defer h.mu.RUnlock()
	room := h.rooms[userID]
	if room == nil || len(room.controllers) == 0 {
		return
	}
	// Snapshot and enqueue under the same read lock. A delayed heartbeat or
	// disconnect must never send stale privacy state after a newer transition.
	if msg.Type == "device.status" {
		online, privacy := room.hostPresence(msg.DeviceID)
		msg.Online, msg.PrivacyActive = &online, &privacy
	}
	out, err := json.Marshal(msg)
	if err != nil {
		return
	}
	for _, c := range room.controllers {
		h.trySend(c, out)
	}
}

func (h *Hub) trySend(p *peer, payload []byte) bool {
	if p.enqueue(payload) {
		return true
	}
	// Closing the socket releases its reader even if the writer is stalled.
	// The existing unregister path retires the peer and its routes.
	p.stop()
	return false
}

func (p *peer) enqueue(payload []byte) bool {
	select {
	case <-p.done:
		return false
	default:
	}
	select {
	case p.sendCh <- payload:
		return true
	default:
		return false
	}
}
