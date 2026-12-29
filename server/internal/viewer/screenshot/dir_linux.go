//go:build linux && !android

package screenshot

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Honor the desktop's localized XDG path without executing shell settings.
func DesktopDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	desktop := filepath.Join(home, "Desktop")
	if config, err := os.UserConfigDir(); err == nil {
		data, _ := os.ReadFile(filepath.Join(config, "user-dirs.dirs"))
		for _, line := range strings.Split(string(data), "\n") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_DESKTOP_DIR="); ok {
				path, _ := strconv.Unquote(value)
				if rel, ok := strings.CutPrefix(path, "$HOME/"); ok {
					desktop = filepath.Join(home, rel)
				} else if filepath.IsAbs(path) {
					desktop = filepath.Clean(path)
				}
				break
			}
		}
	}
	if st, err := os.Stat(desktop); err == nil && st.IsDir() {
		return desktop, nil
	}
	return home, nil
}
