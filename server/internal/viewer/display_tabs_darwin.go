//go:build darwin && cgo

package viewer

import (
	"crypto/rand"
	"fmt"
	"sync"
	"time"

	"xdesk/server/internal/viewer/desktop"
)

var macViewTabs = struct {
	sync.Mutex
	stopped, detached, opening map[uint32]bool
}{stopped: map[uint32]bool{}, detached: map[uint32]bool{}, opening: map[uint32]bool{}}

func macDisplayHidden(id uint32) bool {
	macViewTabs.Lock()
	defer macViewTabs.Unlock()
	return macViewTabs.stopped[id] || macViewTabs.detached[id]
}

func refreshMacDisplays() {
	nativeSelection.mu.Lock()
	defer nativeSelection.mu.Unlock()
	renderNativeDisplays(nativeSelection.visible())
}

func setMacDisplayViewing(s *Session, id uint32, stop, detached bool) {
	nativeSelection.mu.Lock()
	tabs := nativeSelection.visible()
	nativeSelection.mu.Unlock()
	var current bool
	var fallback uint32
	for _, tab := range tabs {
		if tab.ID == id {
			current = tab.Active
			continue
		}
		if !macDisplayHidden(tab.ID) && (fallback == 0 || tab.Main) {
			fallback = tab.ID
		}
	}
	if stop && fallback == 0 {
		return
	}
	macViewTabs.Lock()
	which := macViewTabs.stopped
	if detached {
		which = macViewTabs.detached
	}
	if stop {
		which[id] = true
	} else {
		delete(which, id)
	}
	macViewTabs.Unlock()
	if stop && current {
		selectNativeDisplay(s, fallback)
	}
	if !stop && !detached {
		selectNativeDisplay(s, id)
	}
	refreshMacDisplays()
}

func (s *Session) detachMacDisplay(id uint32) {
	macViewTabs.Lock()
	if macViewTabs.opening[id] {
		macViewTabs.Unlock()
		return
	}
	macViewTabs.opening[id] = true
	macViewTabs.Unlock()
	defer func() {
		macViewTabs.Lock()
		delete(macViewTabs.opening, id)
		macViewTabs.Unlock()
	}()
	var token [12]byte
	if _, err := rand.Read(token[:]); err != nil {
		return
	}
	payload := map[string]any{"id": s.cfg.DeviceID, "name": s.cfg.DeviceName, "display_id": id, "dock_token": fmt.Sprintf("%x", token)}
	if !s.openDesktopWindow("/open-display", payload) {
		return
	}
	setMacDisplayViewing(s, id, true, true)
	ticker := time.NewTicker(750 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			if desktop.WindowRequest("/display-window-open", payload) == 404 {
				setMacDisplayViewing(s, id, false, true)
				return
			}
		}
	}
}

func cycleMacDisplay(s *Session) bool {
	if s == nil {
		return false
	}
	nativeSelection.mu.Lock()
	tabs := nativeSelection.visible()
	nativeSelection.mu.Unlock()
	var visible []DisplayTab
	active := 0
	for _, tab := range tabs {
		if tab.Active {
			active = len(visible)
		}
		if tab.Active || !macDisplayHidden(tab.ID) {
			visible = append(visible, tab)
		}
	}
	if len(visible) < 2 {
		return false
	}
	selectNativeDisplay(s, visible[(active+1)%len(visible)].ID)
	return true
}
