package signaling

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"xdesk/server/internal/auth"
)

var (
	ErrPowerHostOffline = errors.New("device_offline")
	ErrPowerFailed      = errors.New("device_power_failed")
	ErrPowerTimeout     = errors.New("device_power_timeout")
)

type pendingPower struct {
	host   *peer
	result chan error
}

// SendDevicePower waits for the host to accept or reject the OS operation.
func (h *Hub) SendDevicePower(ctx context.Context, userID, deviceID, action string) error {
	id := auth.RandomID("power")
	payload, _ := json.Marshal(map[string]string{"action": action})
	data, _ := json.Marshal(Message{Type: "device.command", SessionID: id, DeviceID: deviceID, Payload: payload})
	h.mu.Lock()
	room := h.rooms[userID]
	if room == nil || room.hosts[deviceID] == nil {
		h.mu.Unlock()
		return ErrPowerHostOffline
	}
	pending := pendingPower{host: room.hosts[deviceID], result: make(chan error, 1)}
	h.power[id] = pending
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.power, id)
		h.mu.Unlock()
	}()
	select {
	case <-pending.host.done:
		return ErrPowerHostOffline
	case pending.host.sendCh <- data:
	default:
		return ErrPowerHostOffline
	}
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	select {
	case result := <-pending.result:
		return result
	case <-pending.host.done:
		select {
		case result := <-pending.result:
			return result
		default:
			return ErrPowerTimeout
		}
	case <-timer.C:
		return ErrPowerTimeout
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Hub) completeDevicePower(p *peer, msg Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	pending, found := h.power[msg.SessionID]
	if !found || pending.host != p {
		return
	}
	delete(h.power, msg.SessionID)
	if msg.Error != "" {
		pending.result <- ErrPowerFailed
	} else {
		pending.result <- nil
	}
}
