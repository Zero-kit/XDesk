package signaling

import (
	"encoding/json"
	"log"
	"time"

	"xdesk/server/internal/stream"
)

const quicSignalGrace = 10 * time.Second

// QUIC desktop media is independent of the signaling socket. A resume can
// transfer its server-side identity only within the same authenticated login,
// and only while the original Host and its remote-control grant are current.
func (h *Hub) resumeQUICSignal(next *peer, peerID, session string) bool {
	if !next.quicResume || next.mobileDeviceID != "" || next.sessionID == "" || session == "" {
		return false
	}
	h.mu.RLock()
	_, old := h.quicResumePeerLocked(next, peerID, session)
	if old == nil {
		h.mu.RUnlock()
		return false
	}
	host, device := old.quicHost, old.auditTargetID
	h.mu.RUnlock()

	// This join checks both the grant identity and device permission. An
	// SQLite wait must not hold up unrelated signaling rooms.
	if !h.store.HostGrantActive(next.userID, device, host.sessionID) {
		return false
	}

	h.mu.Lock()
	room, current := h.quicResumePeerLocked(next, peerID, session)
	if current != old || old.quicHost != host || old.auditTargetID != device {
		h.mu.Unlock()
		return false
	}
	welcome, _ := json.Marshal(Message{
		Type: "ws.ready", To: old.id, QUICResume: true, ResumedSession: session,
	})
	if !next.enqueue(welcome) {
		h.mu.Unlock()
		return false
	}
	next.id = old.id
	next.auditSessionID, next.auditTargetID, next.activeMode = old.auditSessionID, old.auditTargetID, old.activeMode
	next.activeAudit, next.candidateOf, next.quicHost = old.activeAudit, old.candidateOf, old.quicHost
	old.activeAudit, old.candidateOf, old.quicHost = nil, nil, nil
	old.resumeUntil = time.Time{}
	room.controllers[next.id] = next
	old.stop()
	h.mu.Unlock()
	// The writer has not started. Recheck the grant after publishing the
	// peer in case authorization changed between the lookup and the swap.
	if !h.store.HostGrantActive(next.userID, device, host.sessionID) {
		h.revokeSignalPeer(next)
		h.unregisterPeer(next, nil)
		return false
	}
	log.Printf("[signaling] QUIC signaling resumed session=%q", session)
	return true
}

// Caller holds Hub.mu for reading or writing.
func (h *Hub) quicResumePeerLocked(next *peer, peerID, session string) (*userRoom, *peer) {
	room := h.rooms[next.userID]
	if room == nil {
		return nil, nil
	}
	old := room.controllers[peerID]
	now := time.Now()
	if old == nil || !old.quicResume || old.sessionID != next.sessionID || old.auditSessionID != session ||
		old.quicHost == nil || room.hosts[old.auditTargetID] != old.quicHost ||
		!now.Before(old.expires) || (!old.resumeUntil.IsZero() && !now.Before(old.resumeUntil)) {
		return nil, nil
	}
	// A stopped peer is eligible only if this hub explicitly parked it.
	select {
	case <-old.done:
		if old.resumeUntil.IsZero() {
			return nil, nil
		}
	default:
	}
	return room, old
}

func (h *Hub) parkQUICSignal(p *peer, err error) bool {
	// HTTP expiry, explicit server-side revocation, and normal closes must
	// retire their identity immediately.
	reason := stream.WSFailure(err)
	if reason == "" && p.writeFailed.Load() {
		reason = "signal_write_failed"
	}
	if !p.quicResume || reason == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	room := h.rooms[p.userID]
	if room == nil || room.controllers[p.id] != p || p.quicHost == nil ||
		room.hosts[p.auditTargetID] != p.quicHost || !time.Now().Before(p.expires) {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
	}
	p.resumeUntil = p.expires
	if limit := time.Now().Add(quicSignalGrace); limit.Before(p.resumeUntil) {
		p.resumeUntil = limit
	}
	p.stop()
	log.Printf("[signaling] QUIC signaling interrupted session=%q reason=%s", p.auditSessionID, reason)
	time.AfterFunc(time.Until(p.resumeUntil), func() { h.unregisterPeer(p, nil) })
	return true
}

func (h *Hub) revokeSignalPeer(p *peer) {
	h.mu.Lock()
	p.revokedBy = "session_revoked"
	p.resumeUntil = time.Time{}
	h.retireQUICSignalLocked(p)
	p.stop()
	h.mu.Unlock()
}

// Caller holds Hub.mu. Explicit revocation and expired resume windows retire
// the original Host session, including when the controller cannot notify it.
func (h *Hub) retireQUICSignalLocked(p *peer) {
	host := p.quicHost
	p.quicHost = nil
	if room := h.rooms[p.userID]; host == nil || room == nil || room.hosts[p.auditTargetID] != host {
		return
	}
	hangup, _ := json.Marshal(Message{Type: "rtc.hangup", From: p.id, To: host.id, SessionID: p.auditSessionID})
	h.trySend(host, hangup)
}
