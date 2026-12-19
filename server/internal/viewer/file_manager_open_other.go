//go:build !windows

package viewer

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

func openFileManagerWindow(rawURL string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", rawURL).Start()
	}
	return exec.Command("xdg-open", rawURL).Start()
}

func revealLocalPath(p string) {
	clean := filepath.Clean(p)
	if runtime.GOOS == "darwin" {
		_ = exec.Command("open", "-R", clean).Start()
		return
	}
	_ = exec.Command("xdg-open", filepath.Dir(clean)).Start()
}
