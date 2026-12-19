//go:build windows

package hostagent

import (
	"log"
	"sync"
	"syscall"
)

var (
	privacyMu     sync.Mutex
	privacyActive bool

	privacyUser32    = syscall.NewLazyDLL("user32.dll")
	procBlockInput   = privacyUser32.NewProc("BlockInput")
	procPostMessageW = privacyUser32.NewProc("PostMessageW")
	powrprofDLL      = syscall.NewLazyDLL("powrprof.dll")
	procSetSuspend   = powrprofDLL.NewProc("SetSuspendState")
)

const (
	hwndBroadcast  = uintptr(0xFFFF)
	wmSysCommand   = 0x0112
	scMonitorPower = 0xF170
)

// SleepSystem puts Windows into real S3/Modern Standby sleep (not hibernate).
func SleepSystem() error {
	if procSetSuspend.Find() != nil {
		return syscall.Errno(127)
	}
	r, _, err := procSetSuspend.Call(0, 0, 0) // Hibernate=FALSE, Force=FALSE, DisableWakeEvent=FALSE
	if r == 0 {
		return err
	}
	return nil
}

// SetPrivacyBlackout turns off the local physical monitor and blocks local physical
// keyboard/mouse input (when running elevated) while remote control is active.
func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if privacyActive == on {
		return
	}
	privacyActive = on
	if on {
		withInputDesktop(func() {
			if procBlockInput.Find() == nil {
				procBlockInput.Call(1)
			}
			if procPostMessageW.Find() == nil {
				// 2 = monitor power off (PostMessageW avoids deadlocking on hung windows)
				procPostMessageW.Call(hwndBroadcast, wmSysCommand, scMonitorPower, 2)
			}
		})
		log.Printf("[privacy] Windows physical display blackout + local input block enabled")
	} else {
		withInputDesktop(func() {
			if procBlockInput.Find() == nil {
				procBlockInput.Call(0)
			}
			if procPostMessageW.Find() == nil {
				// -1 = monitor power on
				procPostMessageW.Call(hwndBroadcast, wmSysCommand, scMonitorPower, ^uintptr(0))
			}
		})
		log.Printf("[privacy] Windows physical display blackout disabled")
	}
}
