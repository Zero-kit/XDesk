package viewer

func (s *Session) detachWinDisplay(hwnd uintptr, id uint32) {
	procPostMessageW.Call(hwnd, wmAppHideDisplay, uintptr(id), 0)
	if !s.openDesktopWindow("/open-display", map[string]any{
		"id": s.cfg.DeviceID, "name": s.cfg.DeviceName, "display_id": id, "parent_hwnd": hwnd,
	}) {
		procPostMessageW.Call(hwnd, wmAppDetachedClosed, uintptr(id), 0)
	}
}
