//go:build !windows && !linux && (!darwin || !cgo)

package hostagent

import (
	"errors"
	"os/exec"
	"runtime"
	"sync"
)

var (
	privacyMu     sync.Mutex
	privacyActive bool
)

func SleepSystem() error {
	if runtime.GOOS == "darwin" {
		return exec.Command("pmset", "sleepnow").Start()
	}
	return exec.Command("systemctl", "suspend").Start()
}

func privacyDisplayState() (bool, bool) {
	// A display-sleep request doesn't guarantee persistent blackout.
	return IsPrivacyBlackoutActive(), false
}

func IsPrivacyBlackoutActive() bool {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	return privacyActive
}

func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if privacyActive == on {
		return
	}
	if runtime.GOOS == "darwin" {
		if on {
			undo := privacyUndo{Kind: "mac-display"}
			if err := recordPrivacyUndo(undo); err != nil {
				privacyActive = false
				return
			}
			privacyActive = exec.Command("pmset", "displaysleepnow").Run() == nil
			if !privacyActive {
				clearPrivacyUndo(undo)
			}
		} else {
			undo := privacyUndo{Kind: "mac-display"}
			if restorePrivacyDisplay(undo) == nil {
				privacyActive = false
				clearPrivacyUndo(undo)
			}
		}
	}
}

func restorePrivacyDisplay(privacyUndo) error {
	if runtime.GOOS != "darwin" {
		return errors.New("display recovery unavailable on this platform")
	}
	_, err := audioCommand("caffeinate", "-u", "-t", "1")
	return err
}
