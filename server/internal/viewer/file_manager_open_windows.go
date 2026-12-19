//go:build windows

package viewer

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func openFileManagerWindow(rawURL string) error {
	appArg := "--app=" + rawURL
	winSize := "--window-size=980,660"

	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Google", "Chrome", "Application", "chrome.exe"),
	}
	for _, bin := range candidates {
		if bin == "" {
			continue
		}
		if _, err := os.Stat(bin); err == nil {
			cmd := exec.Command(bin, appArg, winSize)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err := cmd.Start(); err == nil {
				return nil
			}
		}
	}
	for _, name := range []string{"msedge.exe", "chrome.exe"} {
		if bin, err := exec.LookPath(name); err == nil {
			cmd := exec.Command(bin, appArg, winSize)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err := cmd.Start(); err == nil {
				return nil
			}
		}
	}
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", rawURL)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

func revealLocalPath(p string) {
	cmd := exec.Command("explorer.exe", "/select,"+filepath.Clean(p))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}
