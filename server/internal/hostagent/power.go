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

// Desktop lock APIs are asynchronous. A successful request is not proof
// that the interactive session is locked. Confirm it before acknowledging
// either a remote command or the final-peer disconnect policy.
func verifySessionLock(ctx context.Context, locked func() bool) error {
	if locked() {
		return nil
	}
	timer := time.NewTicker(150 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("could not confirm that the desktop session is locked: %w", ctx.Err())
		case <-timer.C:
			if locked() {
				return nil
			}
		}
	}
}

func executePowerAction(action string) error {
	action = strings.ToLower(strings.TrimSpace(action))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	switch action {
	case "lock":
		return lockWorkstationFunc()
	case "sleep":
		return SleepSystem()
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
	ps.sendControl(ps.rootCtx, payload, false, true)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
