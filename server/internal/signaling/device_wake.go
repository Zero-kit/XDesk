package signaling

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"xdesk/server/internal/auth"
)

var (
	ErrWakeOffline = errors.New("no_online_relay_host")
	ErrWakeFailed  = errors.New("device_wake_failed")
	ErrWakeTimeout = errors.New("device_wake_timeout")
)

type pendingWake struct {
	target string
	hosts  map[*peer]struct{}
	result chan error
}

// SendWakeToOnlineHosts returns once any participating desktop confirms a
// successful broadcast. WoL cannot tell us whether the target woke up.
func (h *Hub) SendWakeToOnlineHosts(ctx context.Context, userID, target, mac string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	id := auth.RandomID("wake")
	data, _ := json.Marshal(Message{Type: "device.wake", SessionID: id, DeviceID: target, MACAddress: mac})
	pending := &pendingWake{target: target, hosts: make(map[*peer]struct{}), result: make(chan error, 1)}
	h.mu.Lock()
	if room := h.rooms[userID]; room != nil {
		for name, host := range room.hosts {
			if name == target || host.mobileHost {
				continue
			}
			select {
			case host.sendCh <- data:
				pending.hosts[host] = struct{}{}
			default:
			}
		}
	}
	count := len(pending.hosts)
	if count == 0 {
		h.mu.Unlock()
		return 0, ErrWakeOffline
	}
	h.wake[id] = pending
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.wake, id)
		h.mu.Unlock()
	}()
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	select {
	case result := <-pending.result:
		return count, result
	case <-ctx.Done():
		return count, ctx.Err()
	case <-timer.C:
		return count, ErrWakeTimeout
	}
}

func (h *Hub) completeWake(p *peer, msg Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	pending := h.wake[msg.SessionID]
	if pending == nil || pending.target != msg.DeviceID {
		return
	}
	if _, ok := pending.hosts[p]; !ok {
		return
	}
	delete(pending.hosts, p)
	if msg.Error != "" && len(pending.hosts) != 0 {
		return
	}
	delete(h.wake, msg.SessionID)
	if msg.Error != "" {
		pending.result <- ErrWakeFailed
	} else {
		pending.result <- nil
	}
}
