//go:build linux

package hostagent

import (
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
)

var (
	privacyMu       sync.Mutex
	privacyActive   bool
	blackoutOutputs []string
)

func SleepSystem() error {
	return exec.Command("systemctl", "suspend").Start()
}

func xrandrCmd(args ...string) *exec.Cmd {
	cmd := exec.Command("xrandr", args...)
	if os.Getenv("DISPLAY") == "" {
		cmd.Env = append(os.Environ(), "DISPLAY=:0")
	}
	return cmd
}

func connectedXrandrOutputs() []string {
	out, err := xrandrCmd("--query").Output()
	if err != nil {
		return nil
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == "connected" {
			names = append(names, fields[0])
		}
	}
	return names
}

// SetPrivacyBlackout sets RandR software brightness to 0 on all connected X11
// outputs so physical monitors turn pitch-black while screen capture and remote
// input continue working uninterrupted (unlike `xset dpms force off`, which
// wakes immediately on the first mouse/keyboard event).
func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if privacyActive == on {
		return
	}
	privacyActive = on
	if on {
		if strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
			log.Printf("[privacy] linux Wayland session detected: xrandr brightness blackout is only supported on X11")
		}
		outputs := connectedXrandrOutputs()
		if len(outputs) == 0 {
			log.Printf("[privacy] linux blackout skipped: no connected xrandr outputs")
			privacyActive = false
			return
		}
		blackoutOutputs = outputs
		applied := 0
		for _, name := range outputs {
			if out, err := xrandrCmd("--output", name, "--brightness", "0").CombinedOutput(); err != nil {
				log.Printf("[privacy] xrandr blackout failed on %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
			} else {
				applied++
			}
		}
		if applied == 0 {
			privacyActive = false
			blackoutOutputs = nil
			return
		}
		log.Printf("[privacy] linux xrandr brightness blackout enabled on %v", outputs)
		return
	}
	outputs := blackoutOutputs
	if len(outputs) == 0 {
		outputs = connectedXrandrOutputs()
	}
	blackoutOutputs = nil
	for _, name := range outputs {
		if out, err := xrandrCmd("--output", name, "--brightness", "1").CombinedOutput(); err != nil {
			log.Printf("[privacy] xrandr restore failed on %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
		}
	}
	log.Printf("[privacy] linux xrandr brightness restored on %v", outputs)
}
