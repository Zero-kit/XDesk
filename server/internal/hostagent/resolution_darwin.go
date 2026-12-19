//go:build darwin && cgo

package hostagent

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation
#include <CoreGraphics/CoreGraphics.h>
#include <CoreFoundation/CoreFoundation.h>
#include <math.h>
#include <stdlib.h>

static int xdesk_mac_match_display_mode(uint32_t display_id, int target_w, int target_h, int *out_w, int *out_h, CGDisplayModeRef *saved_prev) {
    CGDirectDisplayID did = display_id != 0 ? (CGDirectDisplayID)display_id : CGMainDisplayID();
    CGDisplayModeRef cur = CGDisplayCopyDisplayMode(did);
    if (cur == NULL) return -1;

    CFStringRef optKey = kCGDisplayShowDuplicateLowResolutionModes;
    CFBooleanRef optVal = kCFBooleanTrue;
    CFDictionaryRef opts = CFDictionaryCreate(kCFAllocatorDefault,
        (const void **)&optKey, (const void **)&optVal, 1,
        &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    CFArrayRef modes = CGDisplayCopyAllDisplayModes(did, opts);
    if (opts != NULL) CFRelease(opts);
    if (modes == NULL) {
        CFRelease(cur);
        return -2;
    }

    CGDisplayModeRef best = NULL;
    double bestScore = 1e18;
    double curHz = CGDisplayModeGetRefreshRate(cur);
    CFIndex count = CFArrayGetCount(modes);
    for (CFIndex i = 0; i < count; i++) {
        CGDisplayModeRef m = (CGDisplayModeRef)CFArrayGetValueAtIndex(modes, i);
        if (!CGDisplayModeIsUsableForDesktopGUI(m)) continue;
        // Compare against logical points (width/height) first so HiDPI modes match controller aspect cleanly.
        int mw = (int)CGDisplayModeGetWidth(m);
        int mh = (int)CGDisplayModeGetHeight(m);
        int pw = (int)CGDisplayModeGetPixelWidth(m);
        int ph = (int)CGDisplayModeGetPixelHeight(m);
        if (mw <= 0 || mh <= 0) continue;

        double diffLogical = fabs((double)(mw - target_w)) + fabs((double)(mh - target_h));
        double diffPixel = fabs((double)(pw - target_w)) + fabs((double)(ph - target_h));
        double diff = diffLogical < diffPixel ? diffLogical : diffPixel;
        double mHz = CGDisplayModeGetRefreshRate(m);
        double hzPenalty = (curHz > 0 && mHz > 0 && mHz < curHz - 5.0) ? 120.0 : 0.0;
        // Slightly prefer HiDPI (pw > mw) when logical size matches well.
        double hiDPIBonus = (pw > mw) ? -5.0 : 0.0;
        double score = diff + hzPenalty + hiDPIBonus;
        if (score < bestScore) {
            bestScore = score;
            best = m;
        }
    }

    if (best == NULL) {
        CFRelease(modes);
        CFRelease(cur);
        return -3;
    }

    CGError err = CGDisplaySetDisplayMode(did, best, NULL);
    if (err != kCGErrorSuccess) {
        CFRelease(modes);
        CFRelease(cur);
        return (int)err;
    }

    *out_w = (int)CGDisplayModeGetWidth(best);
    *out_h = (int)CGDisplayModeGetHeight(best);
    if (saved_prev != NULL && *saved_prev == NULL) {
        *saved_prev = cur; // transfer ownership to caller
    } else {
        CFRelease(cur);
    }
    CFRelease(modes);
    return 0;
}

static int xdesk_mac_restore_display_mode(uint32_t display_id, CGDisplayModeRef prev) {
    if (prev == NULL) return 0;
    CGDirectDisplayID did = display_id != 0 ? (CGDirectDisplayID)display_id : CGMainDisplayID();
    CGError err = CGDisplaySetDisplayMode(did, prev, NULL);
    CFRelease(prev);
    return (int)err;
}
*/
import "C"

import (
	"fmt"
	"log"
	"sync"
)

var (
	macResMu    sync.Mutex
	macOrigMode = make(map[uint32]C.CGDisplayModeRef)
)

func MatchDisplayResolution(displayID uint32, targetW, targetH int) (int, int, error) {
	if targetW < 640 || targetH < 480 {
		return 0, 0, fmt.Errorf("无效的目标分辨率 %dx%d", targetW, targetH)
	}
	macResMu.Lock()
	defer macResMu.Unlock()

	saved := macOrigMode[displayID]
	var outW, outH C.int
	rc := C.xdesk_mac_match_display_mode(C.uint32_t(displayID), C.int(targetW), C.int(targetH), &outW, &outH, &saved)
	if rc != 0 {
		return 0, 0, fmt.Errorf("macOS 切换分辨率失败 (code=%d)", int(rc))
	}
	if macOrigMode[displayID] == 0 && saved != 0 {
		macOrigMode[displayID] = saved
	}
	log.Printf("[display] macOS matched display=%d to %dx%d (requested %dx%d)", displayID, int(outW), int(outH), targetW, targetH)
	return int(outW), int(outH), nil
}

func RestoreDisplayResolutions() (bool, error) {
	macResMu.Lock()
	defer macResMu.Unlock()
	if len(macOrigMode) == 0 {
		return false, nil
	}
	var lastErr error
	for id, mode := range macOrigMode {
		if rc := C.xdesk_mac_restore_display_mode(C.uint32_t(id), mode); rc != 0 {
			lastErr = fmt.Errorf("restore display %d failed: %d", id, int(rc))
		}
		delete(macOrigMode, id)
	}
	return true, lastErr
}
