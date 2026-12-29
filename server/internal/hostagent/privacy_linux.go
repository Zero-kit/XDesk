//go:build linux

package hostagent

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"slices"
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
	return startSleepCommand("systemctl", "suspend")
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
func blackoutMutter(register func(privacyUndo) error) (err error) {
	raw, err := runMutterGamma("snapshot", privacyUndo{})
	if err != nil {
		return fmt.Errorf("snapshot Mutter gamma: %w", err)
	}
	var channels map[string][][]uint16
	if err := json.Unmarshal(raw, &channels); err != nil {
		return fmt.Errorf("decode Mutter gamma: %w", err)
	}
	if len(channels) == 0 {
		return fmt.Errorf("no active Mutter outputs")
	}
	waylandMutterCrtcs = make(map[string]privacyUndo, len(channels))
	changed := make([]privacyUndo, 0, len(channels))
	defer func() {
		if err == nil {
			return
		}
		for i := len(changed) - 1; i >= 0; i-- {
			restoreMutterCRTC(changed[i])
		}
	}()
	for _, id := range slices.Sorted(maps.Keys(channels)) {
		lut := channels[id]
		if len(lut) != 3 || len(lut[0]) == 0 || len(lut[0]) > 65536 || len(lut[0]) != len(lut[1]) || len(lut[0]) != len(lut[2]) {
			return fmt.Errorf("invalid Mutter gamma snapshot for CRTC %s", id)
		}
		data, _ := json.Marshal(lut)
		undo := privacyUndo{Kind: "mutter-display", Target: id, Value: string(data)}
		if err := register(undo); err != nil {
			return fmt.Errorf("register gamma restore for CRTC %s: %w", id, err)
		}
		// A failed call can mean a post-write verification timeout.
		waylandMutterCrtcs[id] = undo
		changed = append(changed, undo)
		if _, err := runMutterGamma("blackout", undo); err != nil {
			return fmt.Errorf("blackout Mutter CRTC %s: %w", id, err)
		}
	}
	return nil
}

func restoreMutterCRTC(undo privacyUndo) {
	if err := restorePrivacyDisplay(undo); err != nil {
		log.Printf("[privacy] restore Mutter CRTC %s: %v", undo.Target, err)
		return
	}
	delete(waylandMutterCrtcs, undo.Target)
	clearPrivacyUndo(undo)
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
		if err := blackoutMutter(recordPrivacyUndo); err != nil {
			log.Printf("[privacy] linux Wayland blackout failed: %v", err)
			if len(waylandMutterCrtcs) > 0 && !privacyRetrying {
				privacyRetrying = true
				go retryLinuxPrivacyRestore()
			}
			return
		}
		privacyActive, privacyCovered = true, true
		log.Printf("[privacy] linux Wayland blackout enabled on %d CRTC(s)", len(waylandMutterCrtcs))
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
	for _, undo := range waylandMutterCrtcs {
		restoreMutterCRTC(undo)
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
