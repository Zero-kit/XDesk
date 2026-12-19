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
	procSendMessageW = privacyUser32.NewProc("SendMessageW")
)

const (
	hwndBroadcast  = uintptr(0xFFFF)
	wmSysCommand   = 0x0112
	scMonitorPower = 0xF170
)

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
		if procBlockInput.Find() == nil {
			procBlockInput.Call(1)
		}
		if procSendMessageW.Find() == nil {
			// 2 = monitor power off
			procSendMessageW.Call(hwndBroadcast, wmSysCommand, scMonitorPower, 2)
		}
		log.Printf("[privacy] Windows physical display blackout + local input block enabled")
	} else {
		if procBlockInput.Find() == nil {
			procBlockInput.Call(0)
		}
		if procSendMessageW.Find() == nil {
			// -1 = monitor power on
			procSendMessageW.Call(hwndBroadcast, wmSysCommand, scMonitorPower, ^uintptr(0))
		}
		log.Printf("[privacy] Windows physical display blackout disabled")
	}
}
