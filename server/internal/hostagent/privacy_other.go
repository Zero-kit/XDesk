//go:build !windows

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

func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if privacyActive == on {
		return
	}
	privacyActive = on
	switch runtime.GOOS {
	case "darwin":
		if on {
			_ = exec.Command("pmset", "displaysleepnow").Start()
		} else {
			_ = exec.Command("caffeinate", "-u", "-t", "1").Start()
		}
	case "linux":
		if on {
			_ = exec.Command("xset", "dpms", "force", "off").Start()
		} else {
			_ = exec.Command("xset", "dpms", "force", "on").Start()
		}
	}
}
