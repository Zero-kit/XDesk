package signaling

import (
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"strings"
	"time"

	"xdesk/server/internal/portforward"
	"xdesk/server/internal/store"
)

type forwardKey struct{ user, session string }

type forwardRoute struct {
	controller, host *peer
	device           store.Device
	offer            string
	pending          portforward.Rule
	timer            *time.Timer
	rule             *portforward.Rule
}

func isForwardSignal(msg Message) bool {
	return msg.Purpose == portforward.Purpose || strings.HasPrefix(msg.SessionID, "hl_pf_") || strings.HasPrefix(msg.Type, "port_forward.")
}

func (h *Hub) relayForward(sender *peer, msg Message) {
	id, ok := strings.CutPrefix(msg.SessionID, "hl_pf_")
	if !ok || len(id) != 64 || msg.Purpose != portforward.Purpose || msg.ProtocolVersion != portforward.ProtocolVersion {
		h.sendError(sender, msg.SessionID, "invalid_forward_session")
		return
	}
	if _, err := hex.DecodeString(id); err != nil {
		h.sendError(sender, msg.SessionID, "invalid_forward_session")
		return
	}
	key := forwardKey{sender.userID, msg.SessionID}
	if sender.role == "controller" && (msg.Type == "quic.offer" || msg.Type == "rtc.offer" || msg.Type == "relay.request") {
		dev, err := h.store.GetDevice(sender.userID, msg.To)
		if err != nil {
			h.sendError(sender, msg.SessionID, "device_not_found")
			return
		}
		var request struct {
			Rule portforward.Rule `json:"rule"`
		}
		if json.Unmarshal(msg.Payload, &request) != nil || !validAuditRule(request.Rule, dev.ID) {
			h.sendError(sender, msg.SessionID, "invalid_forward_rule")
			return
		}
		if !dev.AllowRemoteControl {
			h.writeForwardAudit(&forwardRoute{controller: sender, device: dev}, "port_forward.denied", request.Rule, "remote_control_disabled", "", nil)
			h.sendError(sender, msg.SessionID, "host_remote_control_disabled")
			return
		}
		h.mu.Lock()
		room := h.rooms[sender.userID]
		var target *peer
		if room != nil {
			target = room.hosts[msg.To]
		}
		if target == nil || h.forward[key] != nil {
			h.mu.Unlock()
			h.sendError(sender, msg.SessionID, "target_offline")
			return
		}
		expires := sender.expires
		if target.expires.Before(expires) {
			expires = target.expires
		}
		if !expires.After(time.Now()) {
			h.mu.Unlock()
			h.sendError(sender, msg.SessionID, portforward.ErrSessionExpired.Error())
			return
		}
		route := &forwardRoute{controller: sender, host: target, device: dev, offer: msg.Type, pending: request.Rule}
		active := 0
		for _, existing := range h.forward {
			if existing.controller == sender {
				h.mu.Unlock()
				h.sendError(sender, msg.SessionID, "invalid_forward_session")
				return
			}
			if existing.host == target {
				active++
			}
		}
		if active >= portforward.MaxHostSessions {
			h.mu.Unlock()
			h.sendError(sender, msg.SessionID, portforward.ErrLimit.Error())
			return
		}
		h.forward[key] = route
		route.timer = time.AfterFunc(time.Until(expires), func() { h.revokeForward(key, route, "session_expired") })
		h.mu.Unlock()
		h.sendForward(target, sender.id, msg)
		return
	}

	h.mu.RLock()
	route := h.forward[key]
	h.mu.RUnlock()
	if route == nil {
		return
	}
	if sender == route.host && msg.To == route.controller.id && msg.Type == "port_forward.revoked" {
		h.revokeForward(key, route, "permission_revoked")
		return
	}
	if msg.Type == "port_forward.audit" {
		h.auditForward(key, route, sender, msg.Payload)
		return
	}
	validAnswer := msg.Type == "quic.answer" && route.offer == "quic.offer" ||
		msg.Type == "rtc.answer" && route.offer == "rtc.offer" ||
		msg.Type == "port_forward.accepted" && route.offer == "relay.request" ||
		msg.Type == "port_forward.error"
	if sender == route.host && msg.To == route.controller.id && validAnswer {
		if msg.Type == "port_forward.error" {
			h.mu.Lock()
			if h.forward[key] != route {
				h.mu.Unlock()
				return
			}
			delete(h.forward, key)
			route.timer.Stop()
			h.mu.Unlock()
			if msg.Error == portforward.ErrDisabled.Error() {
				h.writeForwardAudit(route, "port_forward.denied", route.pending, msg.Error, "", nil)
			}
		}
		h.sendForward(route.controller, sender.id, msg)
	}
}

func (h *Hub) revokeForward(key forwardKey, route *forwardRoute, reason string) {
	h.mu.Lock()
	if h.forward[key] != route {
		h.mu.Unlock()
		return
	}
	delete(h.forward, key)
	route.timer.Stop()
	h.mu.Unlock()
	h.sendForward(route.host, route.controller.id, forwardMessage("port_forward.close", key.session))
	msg := forwardMessage("port_forward.revoked", key.session)
	if reason == "session_expired" {
		msg.Error = portforward.ErrSessionExpired.Error()
	}
	h.sendForward(route.controller, route.host.id, msg)
	if route.rule != nil {
		h.writeForwardAudit(route, "port_forward.disable", *route.rule, reason, "", nil)
	} else {
		h.writeForwardAudit(route, "port_forward.denied", route.pending, reason, "", nil)
	}
}

func (h *Hub) revokeDeviceForwards(user, device string) {
	h.mu.RLock()
	routes := make(map[forwardKey]*forwardRoute)
	for key, route := range h.forward {
		if key.user == user && route.device.ID == device {
			routes[key] = route
		}
	}
	h.mu.RUnlock()
	for key, route := range routes {
		h.revokeForward(key, route, "remote_control_disabled")
	}
}

func forwardMessage(kind, session string) Message {
	return Message{Type: kind, Purpose: portforward.Purpose, ProtocolVersion: portforward.ProtocolVersion, SessionID: session}
}

func (h *Hub) sendForward(target *peer, from string, msg Message) {
	msg.From = from
	msg.To = target.id
	if out, err := json.Marshal(msg); err == nil {
		h.trySend(target, out)
	}
}

func (h *Hub) ValidateForwardRelay(user, authSession, session, role string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	route := h.forward[forwardKey{user, session}]
	if route == nil || route.offer != "relay.request" {
		return false
	}
	if role == "controller" {
		return route.controller.sessionID == authSession
	}
	return role == "host" && route.host.sessionID == authSession
}

func (h *Hub) removeForwardRoutes(sender *peer) {
	type ended struct {
		key   forwardKey
		route *forwardRoute
	}
	var routes []ended
	h.mu.Lock()
	for key, route := range h.forward {
		if route.controller == sender || route.host == sender {
			delete(h.forward, key)
			route.timer.Stop()
			routes = append(routes, ended{key, route})
		}
	}
	h.mu.Unlock()
	for _, r := range routes {
		other := r.route.host
		if sender == r.route.host {
			other = r.route.controller
		}
		h.sendForward(other, sender.id, forwardMessage("port_forward.close", r.key.session))
		if r.route.rule != nil {
			h.writeForwardAudit(r.route, "port_forward.disable", *r.route.rule, "disconnected", "", nil)
		}
	}
}

type forwardEvent struct {
	Action string           `json:"action"`
	Rule   portforward.Rule `json:"rule"`
	Reason string           `json:"reason,omitempty"`
	IP     string           `json:"resolved_ip,omitempty"`
}

func validAuditRule(rule portforward.Rule, device string) bool {
	return rule.ID != "" && len(rule.ID) <= 128 && rule.Device == device &&
		rule.TargetHost != "" && len(rule.TargetHost) <= 254 && rule.TargetPort != 0
}

func (h *Hub) auditForward(key forwardKey, route *forwardRoute, sender *peer, payload []byte) {
	if len(payload) > 2048 {
		return
	}
	var event forwardEvent
	if json.Unmarshal(payload, &event) != nil || event.Rule.ID != route.pending.ID {
		return
	}
	if event.Action == "port_forward.denied" && sender == route.host {
		event.Rule.Device = route.device.ID
	} else if sender != route.controller || event.Action == "port_forward.denied" {
		return
	}
	if !validAuditRule(event.Rule, route.device.ID) {
		return
	}
	var old *portforward.Rule
	h.mu.Lock()
	if h.forward[key] != route {
		h.mu.Unlock()
		return
	}
	old = route.rule
	if old != nil && old.ID != event.Rule.ID {
		h.mu.Unlock()
		return
	}
	switch event.Action {
	case "port_forward.enable":
		if old != nil {
			h.mu.Unlock()
			return
		}
		route.rule = &event.Rule
	case "port_forward.update":
		if old == nil {
			h.mu.Unlock()
			return
		}
		route.rule = &event.Rule
	case "port_forward.disable":
		if old == nil {
			h.mu.Unlock()
			return
		}
		route.rule = nil
	case "port_forward.denied":
	default:
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	if len(event.Reason) > 64 || strings.ContainsAny(event.Reason, "\r\n") {
		event.Reason = ""
	}
	err := h.writeForwardAudit(route, event.Action, event.Rule, event.Reason, event.IP, old)
	if err == nil && event.Action == "port_forward.disable" {
		h.sendForward(sender, route.host.id, forwardMessage("port_forward.audit_ack", key.session))
	}
}

func (h *Hub) writeForwardAudit(route *forwardRoute, action string, rule portforward.Rule, reason, ip string, old *portforward.Rule) error {
	detail := map[string]any{"rule_id": rule.ID, "target_host": rule.TargetHost, "target_port": rule.TargetPort}
	if reason != "" {
		detail["reason"] = reason
	}
	if addr, err := netip.ParseAddr(ip); err == nil {
		detail["resolved_ip"] = addr.String()
	}
	if action == "port_forward.update" && old != nil {
		detail["old_target_host"], detail["old_target_port"] = old.TargetHost, old.TargetPort
		detail["existing_connections_continue"] = true
	}
	data, _ := json.Marshal(detail)
	return h.store.AddAuditLog(store.AuditLog{
		UserID: route.controller.userID, DeviceID: route.device.ID, DeviceName: route.device.Name,
		SourceDevice: route.controller.sourceDevice, RemoteIP: route.controller.remoteIP, Action: action, Detail: string(data),
	})
}
