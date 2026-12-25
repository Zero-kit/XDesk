package signaling

import (
	"strings"
	"time"
)

type desktopRelayRoute struct {
	controller, host *peer
	done             chan struct{}
}

func (h *Hub) openDesktopRelay(controller, host *peer, session string) bool {
	if session == "" || len(session) > 128 || strings.TrimSpace(session) != session {
		return false
	}
	key := forwardKey{controller.userID, session}
	h.mu.Lock()
	defer h.mu.Unlock()
	room := h.rooms[controller.userID]
	if room == nil || room.controllers[controller.id] != controller || room.hosts[host.deviceID] != host {
		return false
	}
	if route := h.relays[key]; route != nil {
		return route.controller == controller && route.host == host
	}
	for old, route := range h.relays {
		if route.controller == controller {
			h.closeDesktopRelayLocked(old)
		}
	}
	h.relays[key] = &desktopRelayRoute{controller: controller, host: host, done: make(chan struct{})}
	return true
}

func (h *Hub) endDesktopRelay(sender, target *peer, session string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := forwardKey{sender.userID, session}
	if route := h.relays[key]; route != nil &&
		((sender == route.controller && target == route.host) || (sender == route.host && target == route.controller)) {
		h.closeDesktopRelayLocked(key)
	}
}

func (h *Hub) closeDesktopRelayLocked(key forwardKey) {
	close(h.relays[key].done)
	delete(h.relays, key)
}

func (h *Hub) revokeDesktopRelaysForDevice(user, device string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for key, route := range h.relays {
		if key.user == user && route.host.deviceID == device {
			h.closeDesktopRelayLocked(key)
		}
	}
}

// AuthorizeDesktopRelay binds each leg to the login session that owns its signaling peer.
func (h *Hub) AuthorizeDesktopRelay(user, authSession, session, role string) <-chan struct{} {
	h.mu.RLock()
	route := h.relays[forwardKey{user, session}]
	h.mu.RUnlock()
	if route == nil || authSession == "" {
		return nil
	}
	p := route.controller
	if role == "host" {
		p = route.host
	}
	if p.sessionID != authSession || !time.Now().Before(p.expires) {
		return nil
	}
	device, err := h.store.GetDevice(user, route.host.deviceID)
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
