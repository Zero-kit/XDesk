package viewer

import (
	"net/http"
	"os"
	"time"

	"xdesk/server/internal/viewer/desktop"
)

// Open a separate desktop-shell window without moving the active stream.
func (s *Session) openTool(mode string) {
	if active := s.routed(); active != s {
		active.openTool(mode)
		return
	}
	if s.ViewOnly() || (mode != "files" && mode != "terminal" && mode != "workspace") {
		return
	}
	s.openDesktopWindow("/open-tool", map[string]any{"id": s.cfg.DeviceID, "name": s.cfg.DeviceName, "mode": mode, "pid": os.Getpid()})
}

func (s *Session) openDesktopWindow(path string, payload map[string]any) bool {
	if !desktop.Available() {
		s.notifyTransientStatus(Localized("请从 XDesk 桌面端打开此工具", "Open this tool from XDesk Desktop"), 3*time.Second)
		return false
	}
	if desktop.WindowRequest(path, payload) != http.StatusOK {
		s.notifyTransientStatus(Localized("无法打开工具窗口", "Could not open tool window"), 3*time.Second)
		return false
	}
	return true
}
