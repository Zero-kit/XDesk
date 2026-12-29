//go:build darwin && cgo

package viewer

import (
	"crypto/rand"
	"fmt"
	"sync"
	"time"

	"xdesk/server/internal/viewer/desktop"
)

var macOpening sync.Map

func (s *Session) detachMacDisplay(id uint32) {
	if _, opening := macOpening.LoadOrStore(id, true); opening {
		return
	}
	defer macOpening.Delete(id)
	var token [12]byte
	if _, err := rand.Read(token[:]); err != nil {
		return
	}
	payload := map[string]any{"id": s.cfg.DeviceID, "name": s.cfg.DeviceName, "display_id": id, "dock_token": fmt.Sprintf("%x", token)}
	if !s.openDesktopWindow("/open-display", payload) {
		return
	}
	nativeSelection.Hide(id, true, s.SelectDisplay)
	ticker := time.NewTicker(750 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			if desktop.WindowRequest("/display-window-open", payload) == 404 {
				nativeSelection.Reattach(id)
				return
			}
		}
	}
}
