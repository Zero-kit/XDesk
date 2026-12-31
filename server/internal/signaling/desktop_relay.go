package signaling

import (
	"log"
	"strings"
	"time"
)

type desktopRelayRoute struct {
	controller, host *peer
	done             chan struct{}
}

// Collect only tool session IDs under Hub.mu. A slow log sink must not
// block signaling for unrelated users. Never log login IDs or peer text.
type endedTools []string

func (sessions endedTools) log(actor, reason string) {
	for _, sid := range sessions {
		log.Printf("[ws-relay] tool authorization ended session=%q actor=%s reason=%s", sid, actor, reason)
	}
}

// Caller holds Hub.mu and has verified the live peers and session scope.
// Publish the route and the controller's audit identity under the same lock.
func (h *Hub) openDesktopRelayLocked(controller, host *peer, session string) (endedTools, bool) {
	if session == "" || len(session) > 128 || strings.TrimSpace(session) != session {
		return nil, false
	}
	key := forwardKey{controller.userID, session}
	if route := h.relays[key]; route != nil {
		return nil, route.controller == controller && route.host == host
	}
	ended := h.closePeerRelaysLocked(controller)
	h.relays[key] = &desktopRelayRoute{controller: controller, host: host, done: make(chan struct{})}
	return ended, true
}

func (h *Hub) closeDesktopRelayLocked(key forwardKey, ended *endedTools) {
	if a := h.relays[key].controller.activeAudit; a != nil && a.tool != "" {
		*ended = append(*ended, key.session)
	}
	close(h.relays[key].done)
	delete(h.relays, key)
}

func (h *Hub) closePeerRelaysLocked(p *peer) (ended endedTools) {
	h.closeAssistanceLocked(p)
	// Controllers have one foreground session. Use its key before clearing
	// the audit identity so routine handovers never scan other users' routes.
	if p.role == "controller" {
		key := forwardKey{p.userID, p.auditSessionID}
		if route := h.relays[key]; route != nil && route.controller == p {
			h.closeDesktopRelayLocked(key, &ended)
		}
		return ended
	}
	for key, route := range h.relays {
		if route.host == p {
			h.closeDesktopRelayLocked(key, &ended)
		}
	}
	return ended
}

func (h *Hub) revokeDesktopRelaysForDevice(user, device string) {
	var ended endedTools
	h.mu.Lock()
	if room := h.rooms[user]; room != nil && room.hosts[device] != nil {
		h.closeAssistanceLocked(room.hosts[device])
	}
	for key, route := range h.relays {
		if key.user == user && route.host.deviceID == device {
			h.closeDesktopRelayLocked(key, &ended)
		}
	}
	h.mu.Unlock()
	ended.log("server", "device_revoked")
}

// AuthorizeDesktopRelay binds each leg to the login session that owns its signaling peer.
func (h *Hub) AuthorizeDesktopRelay(user, authSession, session, role string) <-chan struct{} {
	h.mu.RLock()
	route := h.relays[forwardKey{user, session}]
	if strings.HasPrefix(session, "assist_") {
		route = h.assists[session]
	}
	h.mu.RUnlock()
	if route == nil || authSession == "" || (role != "host" && role != "controller") {
		return nil
	}
	p := route.controller
	if role == "host" {
		p = route.host
	}
	if p.userID != user || p.sessionID != authSession || !time.Now().Before(p.expires) {
		return nil
	}
	device, err := h.store.GetDevice(route.host.userID, route.host.deviceID)
	if err != nil || !device.AllowRemoteControl {
		return nil
	}
	select {
	case <-route.done:
		return nil
	default:
		return route.done
	}
}
