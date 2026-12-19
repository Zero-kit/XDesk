//go:build linux

package hostagent

import (
	"log"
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

func connectedXrandrOutputs() []string {
	out, err := exec.Command("xrandr", "--query").Output()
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
		outputs := connectedXrandrOutputs()
		if len(outputs) == 0 {
			log.Printf("[privacy] linux blackout skipped: no connected xrandr outputs (Wayland or headless?)")
			return
		}
		blackoutOutputs = outputs
		for _, name := range outputs {
			_ = exec.Command("xrandr", "--output", name, "--brightness", "0").Run()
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
		_ = exec.Command("xrandr", "--output", name, "--brightness", "1").Run()
	}
	log.Printf("[privacy] linux xrandr brightness restored on %v", outputs)
}
