package hostagent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func executePowerAction(action string) error {
	action = strings.ToLower(strings.TrimSpace(action))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	switch action {
	case "lock":
		LockWorkstation()
		return nil
	case "sleep":
		switch runtime.GOOS {
		case "windows":
			return exec.CommandContext(ctx, "rundll32.exe", "powrprof.dll,SetSuspendState", "0,1,0").Start()
		case "darwin":
			return exec.CommandContext(ctx, "pmset", "sleepnow").Start()
		default:
			return exec.CommandContext(ctx, "systemctl", "suspend").Start()
		}
	case "restart":
		switch runtime.GOOS {
		case "windows":
			return exec.CommandContext(ctx, "shutdown", "/r", "/t", "2").Run()
		case "darwin":
			return exec.CommandContext(ctx, "osascript", "-e", `tell application "System Events" to restart`).Run()
		default:
			return exec.CommandContext(ctx, "systemctl", "reboot").Run()
		}
	case "shutdown":
		switch runtime.GOOS {
		case "windows":
			return exec.CommandContext(ctx, "shutdown", "/s", "/t", "2").Run()
		case "darwin":
			return exec.CommandContext(ctx, "osascript", "-e", `tell application "System Events" to shut down`).Run()
		default:
			return exec.CommandContext(ctx, "systemctl", "poweroff").Run()
		}
	default:
		return fmt.Errorf("unsupported power action %q", action)
	}
}

func (a *Agent) handlePowerAction(ps *peerSession, action string) {
	err := executePowerAction(action)
	if err != nil {
		log.Printf("[power] action=%s failed: %v", action, err)
	} else {
		log.Printf("[power] action=%s executed", action)
	}
	payload, _ := json.Marshal(map[string]any{
		"type":   "system.power.ack",
		"action": action,
		"ok":     err == nil,
		"error":  errString(err),
	})
	a.sendCtrlJSON(ps, payload)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
