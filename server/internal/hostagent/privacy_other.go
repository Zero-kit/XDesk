//go:build !windows && !linux && (!darwin || !cgo)

package hostagent

import (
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
	privacyActive = on
	if runtime.GOOS == "darwin" {
		if on {
			_ = exec.Command("pmset", "displaysleepnow").Start()
		} else {
			_ = exec.Command("caffeinate", "-u", "-t", "1").Start()
		}
	}
}
