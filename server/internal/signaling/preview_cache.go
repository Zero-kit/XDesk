package signaling

import (
	"context"
	"encoding/json"
	"slices"
	"time"
)

const (
	previewCacheTTL    = 20 * time.Second
	previewWaitTimeout = 4500 * time.Millisecond
	previewMaxBytes    = 256 * 1024
)

type devicePreview struct {
	data      []byte
	updatedAt time.Time
	lastReqAt time.Time
	waiters   []chan []byte
}

// StorePreview saves an online host's latest JPEG thumbnail in memory (never SQLite)
// and wakes any in-flight preview requests waiting for a fresh frame.
func (h *Hub) StorePreview(userID, deviceID string, jpegData []byte) {
	if len(jpegData) == 0 || len(jpegData) > previewMaxBytes {
		return
	}
	cp := make([]byte, len(jpegData))
	copy(cp, jpegData)
	key := userID + ":" + deviceID

	h.mu.Lock()
	entry := h.previews[key]
	if entry == nil {
		entry = &devicePreview{}
		h.previews[key] = entry
	}
	entry.data = cp
	entry.updatedAt = time.Now()
	waiters := entry.waiters
	entry.waiters = nil
	h.mu.Unlock()

	for _, ch := range waiters {
		select {
		case ch <- cp:
		default:
		}
	}
}

// GetOrRequestPreview returns a cached JPEG thumbnail if fresh (<20s and !force),
// or asks the online host to capture a single frame on demand and waits briefly.
func (h *Hub) GetOrRequestPreview(ctx context.Context, userID, deviceID string, force bool) ([]byte, bool) {
	key := userID + ":" + deviceID
	now := time.Now()

	h.mu.Lock()
	room := h.rooms[userID]
	var hostPeer *peer
	if room != nil {
		hostPeer = room.hosts[deviceID]
	}
	if hostPeer == nil {
		h.mu.Unlock()
		return nil, false
	}
	entry := h.previews[key]
	if entry == nil {
		entry = &devicePreview{}
		h.previews[key] = entry
	}
	if !force && len(entry.data) > 0 && now.Sub(entry.updatedAt) < previewCacheTTL {
		out := entry.data
		h.mu.Unlock()
		return out, true
	}
	shouldReq := force || now.Sub(entry.lastReqAt) >= 5*time.Second
	if shouldReq {
		entry.lastReqAt = now
	}
	waitCh := make(chan []byte, 1)
	entry.waiters = append(entry.waiters, waitCh)
	fallback := entry.data
	h.mu.Unlock()

	if shouldReq {
		req, _ := json.Marshal(Message{Type: "device.preview.req", DeviceID: deviceID})
		h.trySend(hostPeer, req)
	}

	timer := time.NewTimer(previewWaitTimeout)
	defer timer.Stop()
	select {
	case data := <-waitCh:
		return data, len(data) > 0
	case <-timer.C:
	case <-ctx.Done():
	}
	h.mu.Lock()
	entry.waiters = slices.DeleteFunc(entry.waiters, func(ch chan []byte) bool { return ch == waitCh })
	h.mu.Unlock()
	if ctx.Err() != nil {
		return nil, false
	}
	return fallback, len(fallback) > 0
}
