package signaling

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"xdesk/server/internal/auth"
)

var (
	ErrPairingForbidden = errors.New("host_remote_control_disabled")
	ErrPairingOffline   = errors.New("device_offline")
	ErrPairingBusy      = errors.New("account_pairing_busy")
	ErrPairingTimeout   = errors.New("account_pairing_timeout")
	ErrPairingFailed    = errors.New("account_pairing_failed")
)

const maxAccountPairings = 16

type pendingPairing struct {
	host  *peer
	reply chan json.RawMessage
}

// Only the authenticated account HTTP endpoint can initiate this exchange.
// Neither ordinary controller messages nor assistance sessions route it.
func (h *Hub) RequestAccountPairing(ctx context.Context, user, device, publicKey string) (string, error) {
	h.mu.RLock()
	room := h.rooms[user]
	var host *peer
	if room != nil {
		host = room.hosts[device]
	}
	h.mu.RUnlock()
	if host == nil {
		return "", ErrPairingOffline
	}
	if !h.store.HostGrantActive(user, device, host.sessionID) {
		return "", ErrPairingForbidden
	}

	id := auth.RandomID("pair")
	payload, _ := json.Marshal(map[string]string{"public_key": publicKey})
	msg, _ := json.Marshal(Message{Type: "account.pair.request", SessionID: id, Payload: payload})
	reply := make(chan json.RawMessage, 1)
	h.mu.Lock()
	if err := ctx.Err(); err != nil {
		h.mu.Unlock()
		return "", err
	}
	if room.hosts[device] != host {
		h.mu.Unlock()
		return "", ErrPairingOffline
	}
	if len(room.pairings) >= maxAccountPairings || !host.enqueue(msg) {
		h.mu.Unlock()
		return "", ErrPairingBusy
	}
	if room.pairings == nil {
		room.pairings = make(map[string]pendingPairing)
	}
	room.pairings[id] = pendingPairing{host, reply}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(room.pairings, id)
		h.mu.Unlock()
	}()

	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()
	select {
	case data := <-reply:
		var res struct {
			Sealed string `json:"sealed"`
		}
		if json.Unmarshal(data, &res) != nil || len(res.Sealed) != base64.StdEncoding.EncodedLen(256) {
			return "", ErrPairingFailed
		}
		if raw, err := base64.StdEncoding.Strict().DecodeString(res.Sealed); err != nil || len(raw) != 256 {
			return "", ErrPairingFailed
		}
		if !h.store.HostGrantActive(user, device, host.sessionID) {
			return "", ErrPairingForbidden
		}
		return res.Sealed, nil
	case <-host.done:
		return "", ErrPairingOffline
	case <-timer.C:
		return "", ErrPairingTimeout
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (h *Hub) completeAccountPairing(p *peer, msg Message) {
	if p.role != "host" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	room := h.rooms[p.userID]
	if room == nil || room.hosts[p.deviceID] != p {
		return
	}
	pending, ok := room.pairings[msg.SessionID]
	if !ok || pending.host != p {
		return
	}
	delete(room.pairings, msg.SessionID)
	if msg.Error != "" || len(msg.Payload) > 512 {
		msg.Payload = nil
	}
	pending.reply <- msg.Payload
}
