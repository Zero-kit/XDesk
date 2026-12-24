package viewer

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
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

func desktopRequest(ctx context.Context, path string, payload map[string]any) (*http.Response, error) {
	base, token := os.Getenv("XDESK_TAURI_IPC"), os.Getenv("XDESK_TAURI_IPC_TOKEN")
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-XDesk-IPC-Token", token)
	return (&http.Client{Timeout: 5 * time.Second}).Do(req)
}

func desktopWindowRequest(path string, payload map[string]any) int {
	if os.Getenv("XDESK_TAURI_IPC") == "" || os.Getenv("XDESK_TAURI_IPC_TOKEN") == "" {
		return 0
	}
	resp, err := desktopRequest(context.Background(), path, payload)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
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
