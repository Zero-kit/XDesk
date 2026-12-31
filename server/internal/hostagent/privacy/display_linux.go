//go:build linux

package privacy

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	privacyMu       sync.Mutex
	privacyActive   bool
	privacyCovered  bool
	runMutterGamma  = timedGamma(mutterGamma)
	runX11Gamma     = timedGamma(x11Gamma)
	pendingGamma    map[string]privacyUndo
	privacyRetrying bool
)

func DisplayState() (bool, bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	return len(pendingGamma) > 0, privacyActive && privacyCovered
}

func Active() bool {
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

// Register each complete calibration with the recovery worker before
// applying black. Failed writes may also require rollback.
func blackoutGamma(kind string, run gammaRunner, register func(privacyUndo) error) (err error) {
	channels, err := run("snapshot", privacyUndo{})
	if err != nil {
		return fmt.Errorf("snapshot gamma: %w", err)
	}
	if len(channels) == 0 {
		return fmt.Errorf("no active outputs")
	}
	pendingGamma = make(map[string]privacyUndo, len(channels))
	changed := make([]privacyUndo, 0, len(channels))
	defer func() {
		if err == nil {
			return
		}
		for i := len(changed) - 1; i >= 0; i-- {
			restoreGamma(changed[i])
		}
	}()
	for _, id := range slices.Sorted(maps.Keys(channels)) {
		lut := channels[id]
		if !lut.valid() {
			return fmt.Errorf("invalid gamma snapshot for CRTC %s", id)
		}
		data, _ := json.Marshal(lut)
		undo := privacyUndo{Kind: kind, Target: id, Value: string(data)}
		if err := register(undo); err != nil {
			return fmt.Errorf("register gamma restore for CRTC %s: %w", id, err)
		}
		// A failed call can mean a post-write verification timeout.
		pendingGamma[id] = undo
		changed = append(changed, undo)
		if _, err := run("blackout", undo); err != nil {
			return fmt.Errorf("blackout CRTC %s: %w", id, err)
		}
	}
	return nil
}

func restoreGamma(undo privacyUndo) {
	if err := restorePrivacyDisplay(undo); err != nil {
		log.Printf("[privacy] restore CRTC %s: %v", undo.Target, err)
		return
	}
	delete(pendingGamma, undo.Target)
	clearPrivacyUndo(undo)
}

func restorePrivacyDisplay(undo privacyUndo) error {
	switch undo.Kind {
	case "mutter-display":
		_, err := runMutterGamma("restore", undo)
		return err
	case "x11-gamma":
		_, err := runX11Gamma("restore", undo)
		return err
	case "x11-display": // Legacy brightness-only recovery record.
		_, err := xrandrOutput("--output", undo.Target, "--brightness", undo.Value)
		return err
	default:
		return fmt.Errorf("unknown Linux display restore %q", undo.Kind)
	}
}

// Blackout saves and verifies all three gamma channels per active CRTC.
func Blackout(on bool) {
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
	kind, run := "x11-gamma", runX11Gamma
	if isWayland {
		kind, run = "mutter-display", runMutterGamma
	}
	if err := blackoutGamma(kind, run, recordPrivacyUndo); err != nil {
		log.Printf("[privacy] %s blackout failed: %v", kind, err)
		if len(pendingGamma) > 0 && !privacyRetrying {
			privacyRetrying = true
			go retryLinuxPrivacyRestore()
		}
		return
	}
	privacyActive, privacyCovered = true, true
	log.Printf("[privacy] %s blackout enabled on %d CRTC(s)", kind, len(pendingGamma))
}

func restoreLinuxPrivacyLocked() bool {
	for _, undo := range pendingGamma {
		restoreGamma(undo)
	}
	return len(pendingGamma) == 0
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
