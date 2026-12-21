package viewer

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

// Open a separate desktop-shell window without moving the active stream.
func (s *Session) openTool(mode string) {
	if mode != "files" && mode != "terminal" && mode != "workspace" {
		return
	}
	s.openDesktopWindow("/open-tool", map[string]any{"id": s.cfg.DeviceID, "name": s.cfg.DeviceName, "mode": mode})
}

func (s *Session) openDisplayWindow(id uint32) {
	s.openDesktopWindow("/open-display", map[string]any{"id": s.cfg.DeviceID, "name": s.cfg.DeviceName, "display_id": id})
}

func desktopWindowRequest(path string, payload map[string]any) int {
	base, token := os.Getenv("XDESK_TAURI_IPC"), os.Getenv("XDESK_TAURI_IPC_TOKEN")
	if base == "" || token == "" {
		return 0
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, base+path, strings.NewReader(string(body)))
	if err != nil {
		return 0
	}
	req.Header.Set("X-XDesk-IPC-Token", token)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return 0
	}
	return resp.StatusCode
}

func (s *Session) openDesktopWindow(path string, payload map[string]any) bool {
	base, token := os.Getenv("XDESK_TAURI_IPC"), os.Getenv("XDESK_TAURI_IPC_TOKEN")
	if base == "" || token == "" {
		s.notifyTransientStatus(Localized("请从 XDesk 桌面端打开此工具", "Open this tool from XDesk Desktop"), 3*time.Second)
		return false
	}
	if desktopWindowRequest(path, payload) != http.StatusOK {
		s.notifyTransientStatus(Localized("无法打开工具窗口", "Could not open tool window"), 3*time.Second)
		return false
	}
	return true
}
