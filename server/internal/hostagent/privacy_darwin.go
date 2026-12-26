//go:build darwin && cgo

package hostagent

/*
#cgo LDFLAGS: -framework CoreGraphics
#include <CoreGraphics/CoreGraphics.h>

static int xdeskMacPrivacyBlackout(int enable) {
    if (!enable) {
        CGDisplayRestoreColorSyncSettings();
        return 1;
    }
    CGDirectDisplayID displays[16];
    uint32_t count = 0;
    if (CGGetActiveDisplayList(0, NULL, &count) != kCGErrorSuccess ||
        count == 0 || count > 16 ||
        CGGetActiveDisplayList(16, displays, &count) != kCGErrorSuccess || count == 0) {
        return 0;
    }
    for (uint32_t i = 0; i < count; i++) {
        // Zero out the hardware gamma LUT so the physical monitor turns pitch-black
        // while ScreenCaptureKit continues capturing the real desktop and CGEventPost
        // remote mouse/keyboard input continues working without waking or locking macOS.
        if (CGSetDisplayTransferByFormula(
            displays[i],
            0.0f, 0.0f, 1.0f,
            0.0f, 0.0f, 1.0f,
            0.0f, 0.0f, 1.0f
        ) != kCGErrorSuccess) {
            CGDisplayRestoreColorSyncSettings();
            return 0;
        }
    }
    return 1;
}
*/
import "C"

import (
	"log"
	"os/exec"
	"sync"
	"time"
)

var (
	privacyMu     sync.Mutex
	privacyActive bool
	privacyStopCh chan struct{}
)

func SleepSystem() error {
	return exec.Command("pmset", "sleepnow").Start()
}

func privacyDisplayState() (bool, bool) {
	active := IsPrivacyBlackoutActive()
	return active, active
}

func IsPrivacyBlackoutActive() bool {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	return privacyActive
}

// SetPrivacyBlackout blanks all active macOS physical displays at the hardware
// gamma LUT stage so ScreenCaptureKit streaming and remote input continue working
// uninterrupted, re-applying periodically so Night Shift/True Tone/HDR transitions
// do not re-illuminate the screen, and restoring ColorSync settings on exit.
func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if privacyActive == on {
		return
	}
	undo := privacyUndo{Kind: "mac-display"}
	if on {
		if err := recordPrivacyUndo(undo); err != nil {
			log.Printf("[privacy] prepare macOS display recovery: %v", err)
			return
		}
		if C.xdeskMacPrivacyBlackout(1) == 0 {
			clearPrivacyUndo(undo)
			log.Print("[privacy] macOS could not blank every active display")
			return
		}
		privacyActive = true
		stop := make(chan struct{})
		privacyStopCh = stop

		log.Printf("[privacy] macOS hardware gamma LUT blackout enabled")
		go func() {
			ticker := time.NewTicker(1500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					// Serialize hardware writes with restore and ignore ticks from
					// a previous blackout, including after a rapid reconnect.
					privacyMu.Lock()
					if privacyStopCh == stop && C.xdeskMacPrivacyBlackout(1) == 0 {
						privacyActive = false
						privacyStopCh = nil
						_ = restorePrivacyDisplay(undo)
						clearPrivacyUndo(undo)
						privacyMu.Unlock()
						reportPrivacyChange()
						return
					}
					privacyMu.Unlock()
				}
			}
		}()
		return
	}
	privacyActive = false
	close(privacyStopCh)
	privacyStopCh = nil
	_ = restorePrivacyDisplay(undo)
	clearPrivacyUndo(undo)
	log.Printf("[privacy] macOS display ColorSync settings restored")
}

func restorePrivacyDisplay(privacyUndo) error {
	C.xdeskMacPrivacyBlackout(0)
	return nil
}
