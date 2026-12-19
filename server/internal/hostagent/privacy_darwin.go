//go:build darwin && cgo

package hostagent

/*
#cgo LDFLAGS: -framework CoreGraphics
#include <CoreGraphics/CoreGraphics.h>

static void xdeskMacPrivacyBlackout(int enable) {
    if (!enable) {
        CGDisplayRestoreColorSyncSettings();
        return;
    }
    CGDirectDisplayID displays[16];
    uint32_t count = 0;
    if (CGGetActiveDisplayList(16, displays, &count) != kCGErrorSuccess) {
        return;
    }
    for (uint32_t i = 0; i < count; i++) {
        // Zero out the hardware gamma LUT so the physical monitor turns pitch-black
        // while ScreenCaptureKit continues capturing the real desktop and CGEventPost
        // remote mouse/keyboard input continues working without waking or locking macOS.
        CGSetDisplayTransferByFormula(
            displays[i],
            0.0f, 0.0f, 1.0f,
            0.0f, 0.0f, 1.0f,
            0.0f, 0.0f, 1.0f
        );
    }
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
	if privacyActive == on {
		privacyMu.Unlock()
		return
	}
	privacyActive = on
	if on {
		stop := make(chan struct{})
		privacyStopCh = stop
		privacyMu.Unlock()

		C.xdeskMacPrivacyBlackout(1)
		log.Printf("[privacy] macOS hardware gamma LUT blackout enabled")
		go func() {
			ticker := time.NewTicker(1500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					if IsPrivacyBlackoutActive() {
						C.xdeskMacPrivacyBlackout(1)
					}
				}
			}
		}()
		return
	}
	stop := privacyStopCh
	privacyStopCh = nil
	privacyMu.Unlock()
	if stop != nil {
		close(stop)
	}
	C.xdeskMacPrivacyBlackout(0)
	log.Printf("[privacy] macOS display ColorSync settings restored")
}
