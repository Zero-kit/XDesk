//go:build linux && !android && cgo

package viewer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxScreenshotDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if got, err := linuxScreenshotDir(); err != nil || got != home {
		t.Fatalf("fallback = %q, %v", got, err)
	}
	dir := filepath.Join(home, "我的桌面")
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, config} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(config, "user-dirs.dirs"), []byte(`XDG_DESKTOP_DIR="$HOME/我的桌面"`), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := linuxScreenshotDir(); err != nil || got != dir {
		t.Fatalf("desktop = %q, %v", got, err)
	}
}
