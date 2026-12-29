package signaling

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"xdesk/server/internal/store"
)

// An invitation belongs to one live desktop, never to a room.
type assistanceInvite struct {
	host    *peer
	expires time.Time
}

var assistanceSession = regexp.MustCompile("^assist_[a-zA-Z0-9-]{16,64}$")

// Replacing an invitation invalidates the old code. Revocation also ends
// sessions that are waiting for consent or already running.
func (h *Hub) IssueAssistance(user, device string, revoke bool) (string, bool) {
	dev, err := h.store.GetDevice(user, device)
	if err != nil || (!revoke && !dev.AllowRemoteControl) {
		return "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	room := h.rooms[user]
	if room == nil || room.hosts[device] == nil {
		return "", revoke
	}
	host := room.hosts[device]
	if host.mobileHost || !host.assistance {
		return "", false
	}
	for key, inv := range h.invites {
		if inv.host == host || !time.Now().Before(inv.expires) {
			delete(h.invites, key)
		}
	}
	for id, r := range h.assists {
		if r.host == host {
			if !revoke {
				return "", false
			}
			h.endAssistanceLocked(id, nil)
		}
	}
	if revoke {
		return "", true
	}
	code := rand.Text()
	h.invites[sha256.Sum256([]byte(code))] = assistanceInvite{host, time.Now().Add(5 * time.Minute)}
	return code, true
}

func (h *Hub) endAssistanceLocked(id string, from *peer) {
	r := h.assists[id]
	if r == nil {
		return
	}
	close(r.done)
	delete(h.assists, id)
	if from != r.host {
		msg, _ := json.Marshal(Message{Type: "rtc.hangup", SessionID: id, From: r.controller.id, To: r.host.deviceID})
		h.trySend(r.host, msg)
	}
	if from != r.controller {
		msg, _ := json.Marshal(Message{Type: "host.disconnect", SessionID: id, From: "assistance", To: r.controller.id})
		h.trySend(r.controller, msg)
	}
}

func (h *Hub) closeAssistanceLocked(p *peer) {
	for id, route := range h.assists {
		if route.controller == p || route.host == p {
			h.endAssistanceLocked(id, p)
		}
	}
	if p.role == "host" {
		for key, inv := range h.invites {
			if inv.host == p {
				delete(h.invites, key)
			}
		}
	}
}

func (h *Hub) relayAssistance(sender *peer, msg Message) {
	id := msg.SessionID
	if msg.Type == "rtc.hangup" || msg.Type == "host.disconnect" {
		h.mu.Lock()
		if r := h.assists[id]; r != nil && (r.host == sender || r.controller == sender) {
			h.endAssistanceLocked(id, sender)
		}
		h.mu.Unlock()
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if sender.role != "controller" || msg.Type != "relay.request" || msg.To != "assistance" || !assistanceSession.MatchString(id) ||
		len(msg.Payload) > 256 || json.Unmarshal(msg.Payload, &req) != nil || len(req.Code) != 26 {
		h.sendError(sender, id, "invalid_relay_session")
		return
	}
	key := sha256.Sum256([]byte(strings.ToUpper(req.Code)))
	h.mu.RLock()
	inv, found := h.invites[key]
	h.mu.RUnlock()
	if !found || inv.host.userID == sender.userID || !time.Now().Before(inv.expires) {
		h.sendError(sender, id, "invalid_relay_session")
		return
	}
	host := inv.host
	dev, err := h.store.GetDevice(host.userID, host.deviceID)
	if err != nil || !dev.AllowRemoteControl || !h.claimAssistance(key, inv, sender, id) {
		h.sendError(sender, id, "invalid_relay_session")
		return
	}
	_ = h.store.AddAuditLog(store.AuditLog{UserID: host.userID, DeviceID: dev.ID, DeviceName: dev.Name, RemoteIP: sender.remoteIP, Action: "assistance.request", Detail: sender.userID})
}

func (h *Hub) claimAssistance(key [32]byte, inv assistanceInvite, sender *peer, id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	host := inv.host
	now := time.Now()
	if h.invites[key] != inv || !now.Before(inv.expires) || !now.Before(host.expires) || !now.Before(sender.expires) ||
		h.rooms[host.userID] == nil || h.rooms[host.userID].hosts[host.deviceID] != host ||
		h.rooms[sender.userID] == nil || h.rooms[sender.userID].controllers[sender.id] != sender ||
		h.assists[id] != nil || sender.auditSessionID != "" {
		return false
	}
	for _, r := range h.assists {
		if r.controller == sender || r.host == host {
			return false
		}
	}
	delete(h.invites, key)
	// Never forward the invitation or caller-supplied mode and tool options.
	out, _ := json.Marshal(Message{Type: "relay.request", SessionID: id, From: sender.id, To: host.deviceID})
	if !h.trySend(host, out) {
		return false
	}
	h.assists[id] = &desktopRelayRoute{controller: sender, host: host, done: make(chan struct{})}
	return true
}
