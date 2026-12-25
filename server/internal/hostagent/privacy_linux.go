//go:build linux

package hostagent

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	privacyMu          sync.Mutex
	privacyActive      bool
	blackoutOutputs    map[string]string // X11 output -> original brightness
	waylandMutterCrtcs []uint32
	privacyRetrying    bool
)

func SleepSystem() error {
	return exec.Command("systemctl", "suspend").Start()
}

func IsPrivacyBlackoutActive() bool {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	return privacyActive
}

func xrandrOutput(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "xrandr", args...)
	cmd.WaitDelay = 500 * time.Millisecond
	if os.Getenv("DISPLAY") == "" {
		cmd.Env = append(os.Environ(), "DISPLAY=:0")
	}
	return cmd.CombinedOutput()
}

func mutterDisplayCall(method string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gdbus", append([]string{"call", "--session",
		"--dest", "org.gnome.Mutter.DisplayConfig",
		"--object-path", "/org/gnome/Mutter/DisplayConfig",
		"--method", "org.gnome.Mutter.DisplayConfig." + method}, args...)...)
	cmd.WaitDelay = 500 * time.Millisecond
	return cmd.CombinedOutput()
}

// connectedXrandrBrightness returns each connected X11 output and its current brightness.
func connectedXrandrBrightness() map[string]string {
	out, err := xrandrOutput("--verbose")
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
	out, err := mutterDisplayCall("GetCurrentState")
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

	setGamma := func(crtc uint32) error {
		_, err := mutterDisplayCall("SetCrtcGamma", serial, strconv.FormatUint(uint64(crtc), 10), rampStr, rampStr, rampStr)
		return err
	}
	if !zero {
		pending := waylandMutterCrtcs[:0]
		for _, crtc := range waylandMutterCrtcs {
			if err := setGamma(crtc); err != nil {
				pending = append(pending, crtc)
				log.Printf("[privacy] restore Mutter CRTC %d: %v", crtc, err)
			} else {
				clearPrivacyUndo(mutterPrivacyUndo(crtc))
			}
		}
		waylandMutterCrtcs = pending
		return len(pending) == 0
	}

	// Probe CRTC indices 0..7 (Mutter assigns sequential CRTC IDs starting from 0).
	for crtc := uint32(0); crtc < 8; crtc++ {
		undo := mutterPrivacyUndo(crtc)
		if err := recordPrivacyUndo(undo); err != nil {
			log.Printf("[privacy] prepare Mutter recovery: %v", err)
			break
		}
		if err := setGamma(crtc); err == nil {
			waylandMutterCrtcs = append(waylandMutterCrtcs, crtc)
		} else {
			clearPrivacyUndo(undo)
		}
	}
	return len(waylandMutterCrtcs) > 0
}

func mutterPrivacyUndo(crtc uint32) privacyUndo {
	return privacyUndo{Kind: "mutter-display", Target: strconv.FormatUint(uint64(crtc), 10)}
}

func restorePrivacyDisplay(undo privacyUndo) error {
	switch undo.Kind {
	case "mutter-display":
		crtc, err := strconv.ParseUint(undo.Target, 10, 32)
		if err != nil {
			return err
		}
		waylandMutterCrtcs = []uint32{uint32(crtc)}
		if !setMutterGamma(false) {
			return fmt.Errorf("Mutter gamma restore failed for CRTC %d", crtc)
		}
		return nil
	case "x11-display":
		_, err := xrandrOutput("--output", undo.Target, "--brightness", undo.Value)
		return err
	default:
		return fmt.Errorf("unknown Linux display restore %q", undo.Kind)
	}
}

// SetPrivacyBlackout blanks connected Linux monitors while keeping screen capture
// and remote input running: GNOME Wayland uses Mutter SetCrtcGamma; X11 uses
// xrandr --brightness 0 and restores each output's original brightness on exit.
func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if !on {
		privacyActive = false
		if !restoreLinuxPrivacyLocked() && !privacyRetrying {
			privacyRetrying = true
			go retryLinuxPrivacyRestore()
		}
		return
	}
	if privacyActive {
		return
	}
	if !restoreLinuxPrivacyLocked() {
		log.Print("[privacy] previous Linux blackout still has displays awaiting restore")
		return
	}

	isWayland := strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") || os.Getenv("WAYLAND_DISPLAY") != ""
	if isWayland {
		privacyActive = setMutterGamma(true)
		if privacyActive {
			log.Printf("[privacy] linux Wayland Mutter gamma blackout enabled on CRTCs %v", waylandMutterCrtcs)
		} else {
			log.Print("[privacy] linux Wayland blackout unavailable (Mutter DisplayConfig D-Bus not available)")
		}
		return
	}
	outputs := connectedXrandrBrightness()
	blackoutOutputs = make(map[string]string, len(outputs))
	for name, orig := range outputs {
		undo := privacyUndo{Kind: "x11-display", Target: name, Value: orig}
		if err := recordPrivacyUndo(undo); err != nil {
			log.Printf("[privacy] prepare X11 brightness recovery: %v", err)
			break
		}
		if out, err := xrandrOutput("--output", name, "--brightness", "0"); err != nil {
			log.Printf("[privacy] xrandr blackout failed on %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
			clearPrivacyUndo(undo)
		} else {
			blackoutOutputs[name] = orig
		}
	}
	privacyActive = len(blackoutOutputs) > 0
	if privacyActive {
		log.Printf("[privacy] linux xrandr brightness blackout enabled on %d output(s)", len(blackoutOutputs))
	} else {
		log.Print("[privacy] linux xrandr blackout could not be applied")
	}
}

func restoreLinuxPrivacyLocked() bool {
	if len(waylandMutterCrtcs) > 0 && !setMutterGamma(false) {
		log.Print("[privacy] Linux Mutter gamma restore is incomplete")
	}
	for name, orig := range blackoutOutputs {
		if out, err := xrandrOutput("--output", name, "--brightness", orig); err != nil {
			log.Printf("[privacy] xrandr restore failed on %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
		} else {
			delete(blackoutOutputs, name)
			clearPrivacyUndo(privacyUndo{Kind: "x11-display", Target: name})
		}
	}
	return len(waylandMutterCrtcs) == 0 && len(blackoutOutputs) == 0
}

func retryLinuxPrivacyRestore() {
	delays := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}
	for i, delay := range delays {
		time.Sleep(delay)
		privacyMu.Lock()
		done := privacyActive || restoreLinuxPrivacyLocked()
		if done || i == len(delays)-1 {
			privacyRetrying = false
			privacyMu.Unlock()
			if !done {
				log.Print("[privacy] Linux displays still awaiting restore after retries")
			}
			return
		}
		privacyMu.Unlock()
	}
}
