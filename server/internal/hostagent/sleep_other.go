//go:build !windows

package hostagent

import "runtime"

func SleepSystem() error {
	if runtime.GOOS == "darwin" {
		return startSleepCommand("pmset", "sleepnow")
	}
	return startSleepCommand("systemctl", "suspend")
}
