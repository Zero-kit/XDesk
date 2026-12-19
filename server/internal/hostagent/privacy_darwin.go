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
)

var (
	privacyMu     sync.Mutex
	privacyActive bool
)

func SleepSystem() error {
	return exec.Command("pmset", "sleepnow").Start()
}

// SetPrivacyBlackout blanks all active macOS physical displays at the hardware
// gamma LUT stage so ScreenCaptureKit streaming and remote input continue working
// uninterrupted, and restores ColorSync settings immediately when disabled or on exit.
func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if privacyActive == on {
		return
	}
	privacyActive = on
	if on {
		C.xdeskMacPrivacyBlackout(1)
		log.Printf("[privacy] macOS hardware gamma LUT blackout enabled")
	} else {
		C.xdeskMacPrivacyBlackout(0)
		log.Printf("[privacy] macOS display ColorSync settings restored")
	}
}
