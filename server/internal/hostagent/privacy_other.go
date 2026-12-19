//go:build !windows

package hostagent

import (
	"context"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

var (
	privacyMu     sync.Mutex
	privacyActive bool
)

func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if privacyActive == on {
		return
	}
	privacyActive = on
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		if on {
			_ = exec.CommandContext(ctx, "pmset", "displaysleepnow").Start()
		} else {
			_ = exec.CommandContext(ctx, "caffeinate", "-u", "-t", "1").Start()
		}
	case "linux":
		if on {
			_ = exec.CommandContext(ctx, "xset", "dpms", "force", "off").Start()
		} else {
			_ = exec.CommandContext(ctx, "xset", "dpms", "force", "on").Start()
		}
	}
}
