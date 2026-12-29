package hostagent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"xdesk/server/internal/hostagent/gamepad"
	"xdesk/server/internal/hostagent/hostlang"

	"github.com/gorilla/websocket"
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

func startSleepCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			log.Printf("[power] %s sleep request failed: %v", name, err)
		}
	}()
	return nil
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
			return executeMacPower(ctx, "-r", "restart")
		default:
			return exec.CommandContext(ctx, "systemctl", "reboot").Run()
		}
	case "shutdown":
		switch runtime.GOOS {
		case "windows":
			return exec.CommandContext(ctx, "shutdown", "/s", "/t", "2").Run()
		case "darwin":
			return executeMacPower(ctx, "-h", "shut down")
		default:
			return exec.CommandContext(ctx, "systemctl", "poweroff").Run()
		}
	default:
		return fmt.Errorf("unsupported power action %q", action)
	}
}

func executeMacPower(ctx context.Context, flag, verb string) error {
	if os.Geteuid() == 0 {
		out, err := exec.CommandContext(ctx, "/sbin/shutdown", flag, "now").CombinedOutput()
		if err != nil {
			return fmt.Errorf(hostlang.Text("系统电源命令失败：%v %s", "System power command failed: %v %s"), err, strings.TrimSpace(string(out)))
		}
		return nil
	}

	// Interactive hosts keep the graceful GUI request. Service hosts already
	// running as root can use the system shutdown tool even without a desktop.
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e",
		"tell application \"System Events\" to "+verb).CombinedOutput()
	if err == nil {
		return nil
	}
	detail := strings.TrimSpace(string(out))
	switch {
	case strings.Contains(detail, "-1743"):
		return fmt.Errorf("%s", hostlang.Text(
			"macOS 拒绝了自动化权限。请在「隐私与安全性 → 自动化」中允许 XDesk 控制 System Events",
			"macOS denied Automation access. Allow XDesk to control System Events in Privacy & Security → Automation"))
	case ctx.Err() != nil || strings.Contains(detail, "-1712"):
		return fmt.Errorf("%s", hostlang.Text(
			"macOS 电源请求超时。请解锁本机并处理未保存窗口或权限提示",
			"macOS power request timed out. Unlock the host and check for unsaved documents or permission prompts"))
	default:
		return fmt.Errorf(hostlang.Text("macOS 电源请求失败：%v %s", "macOS power request failed: %v %s"), err, detail)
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

func (a *Agent) prepareDevicePower() bool {
	a.peersMu.Lock()
	if a.powerPending {
		a.peersMu.Unlock()
		return false
	}
	a.powerPending = true
	a.cancelPendingLockLocked()
	a.hadPeer = false
	var peers []*peerSession
	for _, slot := range a.peers {
		slot.stopRTCDisconnectLocked()
		slot.cancel()
		if slot.peer != nil {
			peers = append(peers, slot.peer)
		}
	}
	clear(a.peers)
	a.peersMu.Unlock()

	var cleanup sync.WaitGroup
	for _, peer := range peers {
		cleanup.Go(func() { a.shutdownPeer(peer) })
	}
	a.restoreOutput()
	cleanup.Wait()
	a.inputs.resetIdle()
	gamepad.ReleaseAll()
	return true
}

func (a *Agent) handleDevicePower(conn *websocket.Conn, action, id string) {
	var err error
	if a.prepareDevicePower() {
		err = executePowerAction(action)
		reopen := func() {
			a.peersMu.Lock()
			a.powerPending = false
			a.peersMu.Unlock()
		}
		if err != nil {
			reopen()
		} else {
			// Some OS calls return before shutdown begins. Keep new
			// sessions from changing input or privacy in that interval.
			time.AfterFunc(10*time.Second, reopen)
		}
	} else {
		err = fmt.Errorf("%s", hostlang.Text("系统正在处理电源操作", "A system power operation is already in progress"))
	}
	if err != nil {
		log.Printf("[command] power action=%s failed: %v", action, err)
	}
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	if a.ws == conn {
		a.sendWSLocked(signalingEnvelope{Type: "device.command.ack", SessionID: id, Error: errString(err)})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
