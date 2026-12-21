package viewer

import "slices"

// A stopped tab stays in the host inventory. Only the viewing window's
// visible tabs change, so the remote desktop and its applications survive.
func visibleWinDisplays(tabs []DisplayTab) []DisplayTab {
	return slices.DeleteFunc(slices.Clone(tabs), func(tab DisplayTab) bool {
		return (winUI.hiddenDisplays[tab.ID] || winUI.detachedDisplays[tab.ID]) && !tab.Active
	})
}

func stopWinDisplay(s *Session, id uint32) { hideWinDisplay(s, id, false) }

func hideWinDisplay(s *Session, id uint32, temporary bool) {
	if s == nil {
		return
	}
	winUI.mu.Lock()
	tabs := visibleWinDisplays(winUI.displayTabs)
	var fallback uint32
	var found, active bool
	for _, tab := range tabs {
		if tab.ID == id {
			found, active = true, tab.Active
		} else if fallback == 0 || tab.Main {
			fallback = tab.ID
		}
	}
	if found && fallback != 0 {
		if temporary {
			if winUI.detachedDisplays == nil {
				winUI.detachedDisplays = map[uint32]bool{}
			}
			winUI.detachedDisplays[id] = true
		} else {
			if winUI.hiddenDisplays == nil {
				winUI.hiddenDisplays = map[uint32]bool{}
			}
			winUI.hiddenDisplays[id] = true
		}
	}
	winUI.mu.Unlock()
	if found && fallback != 0 {
		if active {
			selectNativeDisplay(s, fallback)
		}
		refreshWinTitleAndBar()
	}
}

func restoreWinDisplay(s *Session, id uint32) {
	if s == nil {
		return
	}
	winUI.mu.Lock()
	delete(winUI.hiddenDisplays, id)
	delete(winUI.detachedDisplays, id)
	winUI.mu.Unlock()
	selectNativeDisplay(s, id)
	refreshWinTitleAndBar()
}

func detachedWinDisplayClosed(id uint32) {
	winUI.mu.Lock()
	delete(winUI.detachedDisplays, id)
	winUI.mu.Unlock()
	refreshWinTitleAndBar()
}

func (s *Session) detachWinDisplay(hwnd uintptr, id uint32) {
	procPostMessageW.Call(hwnd, wmAppHideDisplay, uintptr(id), 0)
	if !s.openDesktopWindow("/open-display", map[string]any{
		"id": s.cfg.DeviceID, "name": s.cfg.DeviceName, "display_id": id, "parent_hwnd": hwnd,
	}) {
		procPostMessageW.Call(hwnd, wmAppDetachedClosed, uintptr(id), 0)
	}
}

func cycleWinDisplay(s *Session) bool {
	if s == nil {
		return false
	}
	winUI.mu.Lock()
	tabs := visibleWinDisplays(winUI.displayTabs)
	winUI.mu.Unlock()
	if len(tabs) < 2 {
		return false
	}
	idx := slices.IndexFunc(tabs, func(tab DisplayTab) bool { return tab.Active })
	selectNativeDisplay(s, tabs[(idx+1)%len(tabs)].ID)
	return true
}
