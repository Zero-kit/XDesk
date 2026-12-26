package signaling

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"xdesk/server/internal/auth"
)

const (
	previewCacheTTL    = 20 * time.Second
	previewWaitTimeout = 4500 * time.Millisecond
	previewMaxBytes    = 256 * 1024
)

// Each capture has one completion channel for all requesting device walls.
// A new request, privacy transition or host connection invalidates the old ID.
type devicePreview struct {
	data      []byte
	updatedAt time.Time
	lastReqAt time.Time
	requestID string
	ready     chan struct{}
	waiters   int
}

func (h *Hub) clearPreviewLocked(key string) {
	if entry := h.previews[key]; entry != nil {
		delete(h.previews, key)
		entry.data = nil
		if entry.ready != nil {
			close(entry.ready)
		}
	}
}

func (room *userRoom) previewHost(deviceID string) *peer {
	if room == nil {
		return nil
	}
	host := room.hosts[deviceID]
	if host == nil || host.mobileHost || host.privacyActive {
		return nil
	}
	return host
}

func (h *Hub) expectedPreviewLocked(userID, deviceID, requestID string) *devicePreview {
	if requestID == "" || h.rooms[userID].previewHost(deviceID) == nil {
		return nil
	}
	entry := h.previews[userID+":"+deviceID]
	if entry == nil || entry.requestID != requestID || time.Since(entry.lastReqAt) > previewWaitTimeout {
		return nil
	}
	return entry
}

// ExpectsPreview lets the HTTP handler discard obsolete uploads before reading
// the body. StorePreview rechecks under the lock after the upload has finished.
func (h *Hub) ExpectsPreview(userID, deviceID, requestID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.expectedPreviewLocked(userID, deviceID, requestID) != nil
}

// StorePreview accepts only the pending capture from the current host.
func (h *Hub) StorePreview(userID, deviceID, requestID string, jpegData []byte) {
	if len(jpegData) == 0 || len(jpegData) > previewMaxBytes {
		return
	}
	cp := slices.Clone(jpegData)
	h.mu.Lock()
	defer h.mu.Unlock()
	entry := h.expectedPreviewLocked(userID, deviceID, requestID)
	if entry == nil {
		return
	}
	entry.data = cp
	entry.updatedAt = time.Now()
	entry.requestID = ""
	close(entry.ready)
	entry.ready = nil
}

// GetOrRequestPreview returns a fresh cached frame or joins a single capture.
func (h *Hub) GetOrRequestPreview(ctx context.Context, userID, deviceID string, force bool) ([]byte, bool) {
	key := userID + ":" + deviceID
	now := time.Now()

	h.mu.Lock()
	host := h.rooms[userID].previewHost(deviceID)
	if host == nil || ctx.Err() != nil {
		h.mu.Unlock()
		return nil, false
	}
	entry := h.previews[key]
	if !force && entry != nil && len(entry.data) > 0 && now.Sub(entry.updatedAt) < previewCacheTTL {
		out := entry.data
		h.mu.Unlock()
		return out, true
	}
	// Keep a short retry interval after cancellation so rapid scrolling does
	// not trigger repeated captures. Manual refresh can bypass an abandoned one.
	if entry == nil || entry.ready == nil || now.Sub(entry.lastReqAt) >= previewWaitTimeout || (force && entry.waiters == 0) {
		h.clearPreviewLocked(key)
		entry = &devicePreview{lastReqAt: now, requestID: auth.RandomID("preview"), ready: make(chan struct{})}
		h.previews[key] = entry
		req, _ := json.Marshal(Message{Type: "device.preview.req", DeviceID: deviceID, SessionID: entry.requestID})
		h.trySend(host, req)
	}
	entry.waiters++
	ready := entry.ready
	h.mu.Unlock()

	// Joining an in-flight capture must not restart the response deadline.
	timer := time.NewTimer(time.Until(entry.lastReqAt.Add(previewWaitTimeout)))
	defer timer.Stop()
	select {
	case <-ready:
	case <-timer.C:
	case <-host.done:
	case <-ctx.Done():
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	entry.waiters--
	// A waiter can wake just as the host enables privacy or reconnects.
	if h.previews[key] != entry || ctx.Err() != nil {
		return nil, false
	}
	return entry.data, len(entry.data) > 0
}
