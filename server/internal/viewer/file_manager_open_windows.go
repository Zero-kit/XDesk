//go:build windows

package viewer

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func openFileManagerViaTauriIPC(rawURL string) bool {
	ipcBase := strings.TrimRight(strings.TrimSpace(os.Getenv("XDESK_TAURI_IPC")), "/")
	ipcTok := strings.TrimSpace(os.Getenv("XDESK_TAURI_IPC_TOKEN"))
	if ipcBase == "" || ipcTok == "" {
		return false
	}
	payload, err := json.Marshal(map[string]string{
		"url":   rawURL,
		"title": Localized("XDesk 文件传输", "XDesk File Transfer"),
	})
	if err != nil {
		return false
	}
	req, err := http.NewRequest(http.MethodPost, ipcBase+"/open-file-manager", bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-XDesk-IPC-Token", ipcTok)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil || resp == nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func openFileManagerWindow(rawURL string) error {
	if openFileManagerViaTauriIPC(rawURL) {
		return nil
	}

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
