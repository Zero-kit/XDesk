package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type WindowState struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	HasPos    bool `json:"has_pos"`
	Maximized bool `json:"maximized"`
}

func windowStatePath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, herr := os.UserHomeDir()
		if herr != nil || home == "" {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "XDesk", "viewer-window.json")
}

func LoadWindow() (WindowState, bool) {
	p := windowStatePath()
	if p == "" {
		return WindowState{}, false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return WindowState{}, false
	}
	var st WindowState
	if json.Unmarshal(raw, &st) != nil {
		return WindowState{}, false
	}
	if st.Width < 760 || st.Height < 460 || st.Width > 16000 || st.Height > 16000 {
		return WindowState{}, false
	}
	return st, true
}

func SaveWindow(st WindowState) {
	if st.Width < 760 || st.Height < 460 || st.Width > 16000 || st.Height > 16000 {
		return
	}
	p := windowStatePath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, p)
	}
}
