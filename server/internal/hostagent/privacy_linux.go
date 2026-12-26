//go:build linux

package hostagent

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	privacyMu          sync.Mutex
	privacyActive      bool
	privacyCovered     bool
	blackoutOutputs    map[string]string // X11 output -> original brightness
	waylandMutterCrtcs map[string]privacyUndo
	privacyRetrying    bool
)

func SleepSystem() error {
	return exec.Command("systemctl", "suspend").Start()
}

func privacyDisplayState() (bool, bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	return len(waylandMutterCrtcs) > 0 || len(blackoutOutputs) > 0, privacyActive && privacyCovered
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

//go:embed mutter_gamma.py
var mutterGammaScript string

var runMutterGamma = func(mode string, undo privacyUndo) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "-I", "-c", mutterGammaScript, mode, undo.Target)
	cmd.Stdin = strings.NewReader(undo.Value)
	cmd.WaitDelay = 250 * time.Millisecond
	return cmd.Output()
}

// Save all original channels in the independent recovery worker before
// changing each output. The stable winsys ID survives API ID reordering.
func blackoutMutter() (bool, bool) {
	raw, err := runMutterGamma("snapshot", privacyUndo{})
	var channels map[string][][]uint16
	if err != nil || json.Unmarshal(raw, &channels) != nil || len(channels) == 0 {
		return false, false
	}
	waylandMutterCrtcs = make(map[string]privacyUndo)
	covered := 0
	for id, lut := range channels {
		if len(lut) != 3 || len(lut[0]) == 0 || len(lut[0]) > 65536 || len(lut[0]) != len(lut[1]) || len(lut[0]) != len(lut[2]) {
			continue
		}
		data, _ := json.Marshal(lut)
		undo := privacyUndo{Kind: "mutter-display", Target: id, Value: string(data)}
		if err := recordPrivacyUndo(undo); err != nil {
			log.Printf("[privacy] register gamma restore: %v", err)
			break
		}
		if _, err := runMutterGamma("blackout", undo); err == nil {
			covered++
		} else if _, restoreErr := runMutterGamma("restore", undo); restoreErr == nil {
			// A failed call can mean a post-write verification timeout.
			clearPrivacyUndo(undo)
			continue
		}
		waylandMutterCrtcs[id] = undo
	}
	return len(waylandMutterCrtcs) > 0, covered == len(channels)
}

func restorePrivacyDisplay(undo privacyUndo) error {
	switch undo.Kind {
	case "mutter-display":
		_, err := runMutterGamma("restore", undo)
		return err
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
		privacyCovered = false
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
		privacyActive, privacyCovered = blackoutMutter()
		if privacyActive {
			log.Printf("[privacy] linux Wayland gamma changes on %d CRTCs, complete=%t", len(waylandMutterCrtcs), privacyCovered)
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
	privacyCovered = privacyActive && len(blackoutOutputs) == len(outputs)
	if privacyActive {
		log.Printf("[privacy] linux xrandr brightness blackout enabled on %d output(s)", len(blackoutOutputs))
	} else {
		log.Print("[privacy] linux xrandr blackout could not be applied")
	}
}

func restoreLinuxPrivacyLocked() bool {
	for id, undo := range waylandMutterCrtcs {
		if err := restorePrivacyDisplay(undo); err != nil {
			log.Printf("[privacy] restore Mutter CRTC %s: %v", id, err)
			continue
		}
		delete(waylandMutterCrtcs, id)
		clearPrivacyUndo(undo)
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
			reportPrivacyChange()
			if !done {
				log.Print("[privacy] Linux displays still awaiting restore after retries")
			}
			return
		}
		privacyMu.Unlock()
	}
}
