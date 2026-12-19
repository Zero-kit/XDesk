//go:build linux

package hostagent

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var (
	privacyMu          sync.Mutex
	privacyActive      bool
	blackoutOutputs    map[string]string // X11 output -> original brightness
	waylandMutterCrtcs []uint32
)

func SleepSystem() error {
	return exec.Command("systemctl", "suspend").Start()
}

func IsPrivacyBlackoutActive() bool {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	return privacyActive
}

func xrandrCmd(args ...string) *exec.Cmd {
	cmd := exec.Command("xrandr", args...)
	if os.Getenv("DISPLAY") == "" {
		cmd.Env = append(os.Environ(), "DISPLAY=:0")
	}
	return cmd
}

// connectedXrandrBrightness returns each connected X11 output and its current brightness.
func connectedXrandrBrightness() map[string]string {
	out, err := xrandrCmd("--verbose").Output()
	if err != nil {
		return nil
	}
	res := make(map[string]string)
	var cur string
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[1] == "connected" {
				cur = fields[0]
				res[cur] = "1"
			} else {
				cur = ""
			}
			continue
		}
		if cur != "" {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "Brightness:") {
				val := strings.TrimSpace(strings.TrimPrefix(trim, "Brightness:"))
				if f, err := strconv.ParseFloat(val, 64); err == nil && f > 0 && f <= 2.0 {
					res[cur] = fmt.Sprintf("%.3f", f)
				}
			}
		}
	}
	return res
}

var mutterSerialRe = regexp.MustCompile(`\(uint32 (\d+),`)

// setMutterGamma uses GNOME Mutter DisplayConfig D-Bus SetCrtcGamma (uuaqaqaq)
// so Wayland physical monitors go pitch-black while PipeWire capture is unaffected.
func setMutterGamma(zero bool) bool {
	if _, err := exec.LookPath("gdbus"); err != nil {
		return false
	}
	out, err := exec.Command(
		"gdbus", "call", "--session",
		"--dest", "org.gnome.Mutter.DisplayConfig",
		"--object-path", "/org/gnome/Mutter/DisplayConfig",
		"--method", "org.gnome.Mutter.DisplayConfig.GetCurrentState",
	).CombinedOutput()
	if err != nil {
		return false
	}
	m := mutterSerialRe.FindStringSubmatch(string(out))
	if len(m) < 2 {
		return false
	}
	serial := m[1]

	// Build a 256-entry uint16 gamma ramp: all zeros for blackout, linear 0..65535 for restore.
	var ramp strings.Builder
	ramp.WriteString("@aq [")
	for i := 0; i < 256; i++ {
		if i > 0 {
			ramp.WriteString(", ")
		}
		if zero {
			ramp.WriteByte('0')
		} else {
			ramp.WriteString(strconv.Itoa(i * 257))
		}
	}
	ramp.WriteByte(']')
	rampStr := ramp.String()

	applied := 0
	var activeCrtcs []uint32
	if !zero && len(waylandMutterCrtcs) > 0 {
		for _, crtc := range waylandMutterCrtcs {
			if err := exec.Command(
				"gdbus", "call", "--session",
				"--dest", "org.gnome.Mutter.DisplayConfig",
				"--object-path", "/org/gnome/Mutter/DisplayConfig",
				"--method", "org.gnome.Mutter.DisplayConfig.SetCrtcGamma",
				serial, strconv.FormatUint(uint64(crtc), 10), rampStr, rampStr, rampStr,
			).Run(); err == nil {
				applied++
			}
		}
		waylandMutterCrtcs = nil
		return applied > 0
	}

	// Probe CRTC indices 0..7 (Mutter assigns sequential CRTC IDs starting from 0).
	for crtc := uint32(0); crtc < 8; crtc++ {
		if err := exec.Command(
			"gdbus", "call", "--session",
			"--dest", "org.gnome.Mutter.DisplayConfig",
			"--object-path", "/org/gnome/Mutter/DisplayConfig",
			"--method", "org.gnome.Mutter.DisplayConfig.SetCrtcGamma",
			serial, strconv.FormatUint(uint64(crtc), 10), rampStr, rampStr, rampStr,
		).Run(); err == nil {
			applied++
			activeCrtcs = append(activeCrtcs, crtc)
		}
	}
	if zero && applied > 0 {
		waylandMutterCrtcs = activeCrtcs
	}
	return applied > 0
}

// SetPrivacyBlackout blanks connected Linux monitors while keeping screen capture
// and remote input running: GNOME Wayland uses Mutter SetCrtcGamma; X11 uses
// xrandr --brightness 0 and restores each output's original brightness on exit.
func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if privacyActive == on {
		return
	}
	privacyActive = on
	isWayland := strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") || os.Getenv("WAYLAND_DISPLAY") != ""

	if on {
		if isWayland {
			if setMutterGamma(true) {
				log.Printf("[privacy] linux Wayland Mutter gamma blackout enabled on CRTCs %v", waylandMutterCrtcs)
				return
			}
			log.Printf("[privacy] linux Wayland blackout unavailable (Mutter DisplayConfig D-Bus not available)")
			privacyActive = false
			return
		}
		outputs := connectedXrandrBrightness()
		if len(outputs) == 0 {
			log.Printf("[privacy] linux blackout skipped: no connected xrandr outputs")
			privacyActive = false
			return
		}
		applied := 0
		saved := make(map[string]string, len(outputs))
		for name, orig := range outputs {
			if out, err := xrandrCmd("--output", name, "--brightness", "0").CombinedOutput(); err != nil {
				log.Printf("[privacy] xrandr blackout failed on %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
			} else {
				saved[name] = orig
				applied++
			}
		}
		if applied == 0 {
			privacyActive = false
			return
		}
		blackoutOutputs = saved
		log.Printf("[privacy] linux xrandr brightness blackout enabled on %d output(s)", applied)
		return
	}

	if isWayland && len(waylandMutterCrtcs) > 0 {
		_ = setMutterGamma(false)
		log.Printf("[privacy] linux Wayland Mutter gamma restored")
		return
	}
	outputs := blackoutOutputs
	blackoutOutputs = nil
	if len(outputs) == 0 {
		outputs = connectedXrandrBrightness()
	}
	for name, orig := range outputs {
		if orig == "" {
			orig = "1"
		}
		if out, err := xrandrCmd("--output", name, "--brightness", orig).CombinedOutput(); err != nil {
			log.Printf("[privacy] xrandr restore failed on %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
		}
	}
	log.Printf("[privacy] linux xrandr brightness restored")
}
