//go:build darwin && cgo

package hostagent

/*
#cgo LDFLAGS: -framework CoreGraphics -framework ApplicationServices -framework CoreFoundation -framework AppKit -framework Foundation
#include <CoreGraphics/CoreGraphics.h>
#include <ApplicationServices/ApplicationServices.h>
#include <CoreFoundation/CoreFoundation.h>
#include <dlfcn.h>
#include <math.h>
#include <stdbool.h>
#include <stdlib.h>
#include "clipboard_darwin.h"
#include "cursor_darwin.h"

static int xdesk_mac_post_event_trusted(void) {
    return (AXIsProcessTrusted() || CGPreflightPostEventAccess()) ? 1 : 0;
}

static int xdesk_mac_locked(void) {
    CFDictionaryRef session = CGSessionCopyCurrentDictionary();
    if (!session) return 0;
    CFTypeRef value = CFDictionaryGetValue(session, CFSTR("CGSSessionScreenIsLocked"));
    int locked = value && CFEqual(value, kCFBooleanTrue);
    CFRelease(session);
    return locked;
}

// macOS's Lock Screen shortcut, using the host's existing input permission.
// No automation prompt, shell command, or dependency on display sleep policy.
static int xdesk_mac_lock(void) {
    if (!xdesk_mac_post_event_trusted()) return 0;
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, 12, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, 12, false);
    if (down && up) {
        CGEventSetFlags(down, kCGEventFlagMaskControl | kCGEventFlagMaskCommand);
        CGEventSetFlags(up, 0);
        CGEventPost(kCGHIDEventTap, down);
        CGEventPost(kCGHIDEventTap, up);
    }
    int sent = down && up;
    if (down) CFRelease(down);
    if (up) CFRelease(up);
    return sent;
}

static CGEventSourceRef xdesk_mac_event_source(void) {
    static CGEventSourceRef src = NULL;
    static int inited = 0;
    if (!inited) {
        inited = 1;
        src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        if (src != NULL) {
            // Zero the default 250ms local event suppression interval after cursor warps.
            CGEventSourceSetLocalEventsSuppressionInterval(src, 0.0);
        }
    }
    return src;
}

typedef bool (*xdesk_cgs_cursor_visible_fn)(void);
static int xdesk_mac_cursor_is_visible(void) {
    static int inited = 0;
    static xdesk_cgs_cursor_visible_fn fn = NULL;
    if (!inited) {
        fn = (xdesk_cgs_cursor_visible_fn)dlsym(RTLD_DEFAULT, "CGSCursorIsVisible");
        inited = 1;
    }
    if (fn != NULL) {
        return fn() ? 1 : 0;
    }
    return 1;
}

static void xdesk_mac_screen_size(int *w, int *h) {
    CGDirectDisplayID id = CGMainDisplayID();
    *w = (int)CGDisplayPixelsWide(id);
    *h = (int)CGDisplayPixelsHigh(id);
}

static CGPoint xdesk_mac_cursor_pos(void) {
    CGEventRef ev = CGEventCreate(NULL);
    if (!ev) return CGPointZero;
    CGPoint pt = CGEventGetLocation(ev);
    CFRelease(ev);
    return pt;
}

static int gLeftDown = 0;
static int gRightDown = 0;
static uint32_t gOtherDown = 0;
static int gWheelRemainderX = 0, gWheelRemainderY = 0;
static int gHasAbsPos = 0;
static double gLastAbsX = 0;
static double gLastAbsY = 0;
static CGEventFlags gModFlags = 0;
static double gLastClickSec = 0;
static CGPoint gLastClickPos = {0, 0};
static int gLastClickBtn = -1;
static int64_t gClickCount = 0;

static void xdesk_mac_reset_input_state(void) {
    gLeftDown = 0;
    gRightDown = 0;
    gOtherDown = 0;
    gWheelRemainderX = gWheelRemainderY = 0;
    gHasAbsPos = 0;
    gLastAbsX = 0;
    gLastAbsY = 0;
    gModFlags = 0;
    gLastClickSec = 0;
    gLastClickBtn = -1;
    gClickCount = 0;
}

static CGEventType xdesk_mac_move_type(void) {
    if (gLeftDown) return kCGEventLeftMouseDragged;
    if (gRightDown) return kCGEventRightMouseDragged;
    if (gOtherDown) return kCGEventOtherMouseDragged;
    return kCGEventMouseMoved;
}

static CGMouseButton xdesk_mac_move_button(void) {
    if (gLeftDown) return kCGMouseButtonLeft;
    if (gRightDown) return kCGMouseButtonRight;
    if (gOtherDown) return (CGMouseButton)__builtin_ctz(gOtherDown);
    return kCGMouseButtonLeft;
}

static void xdesk_mac_mouse_move_rel(int dx, int dy) {
    gHasAbsPos = 0;
    CGPoint cur = xdesk_mac_cursor_pos();
    CGDirectDisplayID id = CGMainDisplayID();
    uint32_t count = 0;
    if (CGGetDisplaysWithPoint(cur, 1, &id, &count) != kCGErrorSuccess || count == 0) {
        id = CGMainDisplayID();
    }
    CGRect bounds = CGDisplayBounds(id);
    double nx = fmin(CGRectGetMaxX(bounds) - 1, fmax(CGRectGetMinX(bounds), cur.x + dx));
    double ny = fmin(CGRectGetMaxY(bounds) - 1, fmax(CGRectGetMinY(bounds), cur.y + dy));

    CGEventRef ev = CGEventCreateMouseEvent(xdesk_mac_event_source(), xdesk_mac_move_type(), CGPointMake(nx, ny), xdesk_mac_move_button());
    if (ev != NULL) {
        CGEventSetIntegerValueField(ev, kCGMouseEventDeltaX, dx);
        CGEventSetIntegerValueField(ev, kCGMouseEventDeltaY, dy);
        CGEventSetFlags(ev, gModFlags);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void xdesk_mac_mouse_move_abs(uint32_t display_id, double normX, double normY) {
    if (normX < 0) normX = 0;
    if (normX > 1) normX = 1;
    if (normY < 0) normY = 0;
    if (normY > 1) normY = 1;
    CGDirectDisplayID id = display_id != 0 ? (CGDirectDisplayID)display_id : CGMainDisplayID();
    CGRect bounds = CGDisplayBounds(id);
    if (bounds.size.width <= 0 || bounds.size.height <= 0) {
        id = CGMainDisplayID();
        bounds = CGDisplayBounds(id);
    }
    double px = bounds.origin.x + normX * (bounds.size.width - 1);
    double py = bounds.origin.y + normY * (bounds.size.height - 1);
    gLastAbsX = px;
    gLastAbsY = py;
    gHasAbsPos = 1;
    CGEventRef ev = CGEventCreateMouseEvent(xdesk_mac_event_source(), xdesk_mac_move_type(), CGPointMake(px, py), xdesk_mac_move_button());
    if (ev != NULL) {
        CGEventSetFlags(ev, gModFlags);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void xdesk_mac_mouse_button(int btn, int down) {
    CGPoint cur = gHasAbsPos ? CGPointMake(gLastAbsX, gLastAbsY) : xdesk_mac_cursor_pos();
    CGEventType type;
    CGMouseButton cgBtn;
    if (btn == 2) {
        gRightDown = down ? 1 : 0;
        cgBtn = kCGMouseButtonRight;
        type = down ? kCGEventRightMouseDown : kCGEventRightMouseUp;
    } else if (btn == 1) {
        cgBtn = kCGMouseButtonCenter;
        type = down ? kCGEventOtherMouseDown : kCGEventOtherMouseUp;
    } else if (btn >= 3) {
        cgBtn = (CGMouseButton)btn;
        type = down ? kCGEventOtherMouseDown : kCGEventOtherMouseUp;
    } else {
        gLeftDown = down ? 1 : 0;
        cgBtn = kCGMouseButtonLeft;
        type = down ? kCGEventLeftMouseDown : kCGEventLeftMouseUp;
    }
    if (cgBtn >= kCGMouseButtonCenter && cgBtn < 32) {
        uint32_t bit = 1u << cgBtn;
        if (down) gOtherDown |= bit;
        else gOtherDown &= ~bit;
    }
    if (down != 0) {
        double now = CFAbsoluteTimeGetCurrent();
        if (btn == gLastClickBtn && (now - gLastClickSec) <= 0.5 && fabs(cur.x - gLastClickPos.x) <= 6.0 && fabs(cur.y - gLastClickPos.y) <= 6.0) {
            gClickCount = (gClickCount % 3) + 1;
        } else {
            gClickCount = 1;
        }
        gLastClickSec = now;
        gLastClickPos = cur;
        gLastClickBtn = btn;
    }
    CGEventRef ev = CGEventCreateMouseEvent(xdesk_mac_event_source(), type, cur, cgBtn);
    if (ev != NULL) {
        CGEventSetIntegerValueField(ev, kCGMouseEventClickState, gClickCount > 0 ? gClickCount : 1);
        if (btn >= 3) {
            CGEventSetIntegerValueField(ev, kCGMouseEventButtonNumber, btn);
        }
        CGEventSetFlags(ev, gModFlags);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void xdesk_mac_mouse_wheel(int dx, int dy) {
    dx += gWheelRemainderX;
    dy += gWheelRemainderY;
    gWheelRemainderX = dx % 10;
    gWheelRemainderY = dy % 10;
    if (dx / 10 == 0 && dy / 10 == 0) return;
    CGEventRef ev = CGEventCreateScrollWheelEvent(xdesk_mac_event_source(), kCGScrollEventUnitPixel, 2, (int32_t)(dy / 10), (int32_t)(dx / 10));
    if (ev != NULL) {
        CGEventSetFlags(ev, gModFlags);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static CGEventFlags xdesk_mac_modifier_flag(uint16_t keycode) {
    switch (keycode) {
    case 56: case 60: return kCGEventFlagMaskShift;
    case 59: case 62: return kCGEventFlagMaskControl;
    case 58: case 61: return kCGEventFlagMaskAlternate;
    case 55: case 54: return kCGEventFlagMaskCommand;
    case 57:          return kCGEventFlagMaskAlphaShift;
    default:          return 0;
    }
}

static void xdesk_mac_key(uint16_t keycode, int down) {
    CGEventFlags modFlag = xdesk_mac_modifier_flag(keycode);
    if (modFlag != 0) {
        if (down != 0) {
            gModFlags |= modFlag;
        } else {
            gModFlags &= ~modFlag;
        }
        CGEventRef ev = CGEventCreateKeyboardEvent(xdesk_mac_event_source(), (CGKeyCode)keycode, down != 0);
        if (ev != NULL) {
            CGEventSetType(ev, kCGEventFlagsChanged);
            CGEventSetFlags(ev, gModFlags);
            CGEventPost(kCGHIDEventTap, ev);
            CFRelease(ev);
        }
        return;
    }
    CGEventRef ev = CGEventCreateKeyboardEvent(xdesk_mac_event_source(), (CGKeyCode)keycode, down != 0);
    if (ev != NULL) {
        CGEventSetFlags(ev, gModFlags);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void xdesk_mac_type_unicode(const uint16_t *chars, int count) {
    if (chars == NULL || count <= 0) return;
    CGEventSourceRef src = xdesk_mac_event_source();
    CGEventRef down = CGEventCreateKeyboardEvent(src, 0, true);
    if (down != NULL) {
        CGEventKeyboardSetUnicodeString(down, (UniCharCount)count, (const UniChar *)chars);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    CGEventRef up = CGEventCreateKeyboardEvent(src, 0, false);
    if (up != NULL) {
        CGEventKeyboardSetUnicodeString(up, (UniCharCount)count, (const UniChar *)chars);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }
}
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"log"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"
)

// Pointer datagrams and reliable controls arrive on different goroutines.
// The CGEvent source, modifiers, button masks and drag position are shared.
var macInputMu sync.Mutex
var macLastTrustWarnMs, macNextTrustCheckMs atomic.Int64

func macPadMappingTrusted() bool { return C.xdesk_mac_post_event_trusted() != 0 }

func warnIfMacInputUntrusted() {
	// Trust is enforced by macOS on every post. Only rate-limit the
	// diagnostic probe, which can otherwise run 500 times per second.
	now := time.Now().UnixMilli()
	next := macNextTrustCheckMs.Load()
	if now < next || !macNextTrustCheckMs.CompareAndSwap(next, now+1000) || C.xdesk_mac_post_event_trusted() != 0 {
		return
	}
	prev := macLastTrustWarnMs.Load()
	if prev > 0 && now-prev < 60_000 {
		return
	}
	if macLastTrustWarnMs.CompareAndSwap(prev, now) {
		log.Printf("[input] macOS Accessibility permission not granted to xdesk-host; remote mouse/keyboard events will be ignored by macOS (re-grant XDesk in System Settings -> Privacy & Security -> Accessibility and restart)")
	}
}

type cursorSampler struct{}

func (*cursorSampler) close() {}

func (*cursorSampler) read(displayID uint32, _ string) (cursorObservation, bool) {
	id := C.CGDirectDisplayID(displayID)
	if id == 0 {
		id = C.CGMainDisplayID()
	}
	// CGEventGetLocation and CGDisplayBounds both use global logical points.
	// Pixel dimensions on a Retina output would offset the warp center.
	b := C.CGDisplayBounds(id)
	left, top := int(b.origin.x), int(b.origin.y)
	bounds := image.Rect(left, top, left+int(b.size.width), top+int(b.size.height))
	pt := C.xdesk_mac_cursor_pos()
	o := cursorObservation{
		CursorSample: CursorSample{X: int(pt.x), Y: int(pt.y), CursorShowing: C.xdesk_mac_cursor_is_visible() != 0},
		bounds:       bounds,
		warpTarget:   bounds,
	}
	if o.CursorShowing {
		o.img, _ = CaptureCursorImage()
		o.shape = CurrentCursorShape()
	}
	return o, true
}

func muteOutput() (restoreMute, error) {
	state, err := audioCommand("osascript", "-e", "output muted of (get volume settings)")
	if err != nil {
		return nil, err
	}
	return muteCommand(state, "true", "false", recordedMute(privacyUndo{Kind: "mac-audio"}, func(on bool) error {
		flag := "false"
		if on {
			flag = "true"
		}
		_, err := audioCommand("osascript", "-e", "set volume output muted "+flag)
		return err
	}))
}

func InjectMouseRelative(dx, dy int) {
	warnIfMacInputUntrusted()
	macInputMu.Lock()
	C.xdesk_mac_mouse_move_rel(C.int(dx), C.int(dy))
	macInputMu.Unlock()
}

func injectMouseOnDisplay(displayID uint32, nx, ny float64) {
	warnIfMacInputUntrusted()
	macInputMu.Lock()
	C.xdesk_mac_mouse_move_abs(C.uint32_t(displayID), C.double(nx), C.double(ny))
	macInputMu.Unlock()
}

func InjectMouseButton(button int, down bool) {
	warnIfMacInputUntrusted()
	d := 0
	if down {
		d = 1
	}
	macInputMu.Lock()
	C.xdesk_mac_mouse_button(C.int(button), C.int(d))
	macInputMu.Unlock()
}

func InjectMouseWheelXY(dx, dy int) {
	if dx == 0 && dy == 0 {
		return
	}
	warnIfMacInputUntrusted()
	macInputMu.Lock()
	C.xdesk_mac_mouse_wheel(C.int(dx), C.int(dy))
	macInputMu.Unlock()
}

func InjectKey(vk uint16, down bool) {
	kc, ok := vkToMacKeyCode(vk)
	if !ok {
		return
	}
	warnIfMacInputUntrusted()
	d := 0
	if down {
		d = 1
	}
	macInputMu.Lock()
	C.xdesk_mac_key(C.uint16_t(kc), C.int(d))
	macInputMu.Unlock()
}

var macTypeTextMu sync.Mutex

// InjectText types arbitrary Unicode text as keystrokes via CGEventKeyboardSetUnicodeString.
func InjectText(text string) {
	macTypeTextMu.Lock()
	defer macTypeTextMu.Unlock()
	for _, r := range text {
		switch r {
		case '\n':
			InjectKey(0x0D, true)
			InjectKey(0x0D, false)
		case '\t':
			InjectKey(0x09, true)
			InjectKey(0x09, false)
		default:
			units := utf16.Encode([]rune{r})
			if len(units) > 0 {
				macInputMu.Lock()
				C.xdesk_mac_type_unicode((*C.uint16_t)(unsafe.Pointer(&units[0])), C.int(len(units)))
				macInputMu.Unlock()
			}
		}
		time.Sleep(4 * time.Millisecond)
	}
}

func ResetInputState() {
	macInputMu.Lock()
	C.xdesk_mac_reset_input_state()
	macInputMu.Unlock()
}

var (
	macCursorMu       sync.Mutex
	macLastCursorSeed int32
	macHasCursorSeed  bool
	macLastCursorHash string
	macLastCursorImg  CursorImage
	macLastCursorAt   time.Time
)

func CaptureCursorImage() (CursorImage, bool) {
	seed := int32(C.xdesk_mac_cursor_seed())
	macCursorMu.Lock()
	if seed >= 0 && macHasCursorSeed && seed == macLastCursorSeed {
		img := macLastCursorImg
		macCursorMu.Unlock()
		return img, img.Hash != "" || img.Empty
	}
	if seed < 0 && !macLastCursorAt.IsZero() && time.Since(macLastCursorAt) < 150*time.Millisecond {
		img := macLastCursorImg
		macCursorMu.Unlock()
		return img, img.Hash != "" || img.Empty
	}
	macCursorMu.Unlock()

	var w, h, hx, hy C.int
	ptr := C.xdesk_mac_capture_cursor_rgba(&w, &h, &hx, &hy)
	if ptr == nil || w <= 0 || h <= 0 {
		if ptr != nil {
			C.free(unsafe.Pointer(ptr))
		}
		if seed >= 0 {
			macCursorMu.Lock()
			macLastCursorSeed = seed
			macHasCursorSeed = true
			macCursorMu.Unlock()
		}
		return CursorImage{}, false
	}
	byteLen := int(w) * int(h) * 4
	raw := C.GoBytes(unsafe.Pointer(ptr), C.int(byteLen))
	C.free(unsafe.Pointer(ptr))

	hasVisible := false
	for i := 3; i < len(raw); i += 4 {
		if raw[i] > 0 {
			hasVisible = true
			break
		}
	}

	hash := cursorImageHash(raw, int(hx), int(hy), int(w), int(h))

	macCursorMu.Lock()
	macLastCursorAt = time.Now()
	if seed >= 0 {
		macLastCursorSeed = seed
		macHasCursorSeed = true
	}
	if hash == macLastCursorHash {
		img := macLastCursorImg
		macCursorMu.Unlock()
		return img, img.Hash != "" || img.Empty
	}
	macCursorMu.Unlock()

	out := CursorImage{
		HotX:  int(hx),
		HotY:  int(hy),
		W:     int(w),
		H:     int(h),
		Hash:  hash,
		Empty: !hasVisible,
	}
	if hasVisible {
		img := &image.NRGBA{
			Pix:    raw,
			Stride: int(w) * 4,
			Rect:   image.Rect(0, 0, int(w), int(h)),
		}
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, img); err != nil {
			return CursorImage{}, false
		}
		out.PNG = base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	}

	macCursorMu.Lock()
	macLastCursorHash = hash
	macLastCursorImg = out
	macCursorMu.Unlock()
	return out, true
}

func LockWorkstation() error {
	locked := func() bool { return C.xdesk_mac_locked() != 0 }
	if locked() {
		return nil
	}
	if C.xdesk_mac_lock() == 0 {
		return errors.New("could not send Lock Screen shortcut without Accessibility access")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return verifySessionLock(ctx, locked)
}

func PrimaryScreenInfo() (int, int) {
	var w, h C.int
	C.xdesk_mac_screen_size(&w, &h)
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	return int(w), int(h)
}

var macClipCache struct {
	mu        sync.Mutex
	textCount int64
	textValid bool
	text      string
	imgCount  int64
	imgValid  bool
	img       []byte
}

func WriteClipboardText(text string) bool {
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	macClipCache.mu.Lock()
	defer macClipCache.mu.Unlock()
	if C.xdesk_mac_clipboard_write_text(cs) == 0 {
		return false
	}
	cnt := int64(C.xdesk_mac_clipboard_change_count())
	macClipCache.textCount = cnt
	macClipCache.textValid = true
	macClipCache.text = text
	return true
}

func clipboardRevision() uint64 {
	return uint64(C.xdesk_mac_clipboard_change_count())
}

func ReadClipboardText() string {
	macClipCache.mu.Lock()
	defer macClipCache.mu.Unlock()
	cnt := int64(C.xdesk_mac_clipboard_change_count())
	if macClipCache.textValid && macClipCache.textCount == cnt {
		return macClipCache.text
	}

	cs := C.xdesk_mac_clipboard_read_text()
	var s string
	if cs != nil {
		s = C.GoString(cs)
		C.free(unsafe.Pointer(cs))
	}
	afterCnt := int64(C.xdesk_mac_clipboard_change_count())
	if afterCnt == cnt {
		macClipCache.textCount = cnt
		macClipCache.textValid = true
		macClipCache.text = s
	}
	return s
}

func vkToMacKeyCode(vk uint16) (uint16, bool) {
	m := map[uint16]uint16{
		0x08: 51,  // Backspace
		0x09: 48,  // Tab
		0x0D: 36,  // Enter
		0x10: 56,  // Shift
		0x11: 59,  // Ctrl
		0x12: 58,  // Alt/Option
		0x14: 57,  // CapsLock
		0x1B: 53,  // Escape
		0x20: 49,  // Space
		0x21: 116, // PageUp
		0x22: 121, // PageDown
		0x23: 119, // End
		0x24: 115, // Home
		0x25: 123, // Left
		0x26: 126, // Up
		0x27: 124, // Right
		0x28: 125, // Down
		0x2E: 117, // Delete (Forward)
		0x5B: 55,  // Cmd
		0x5C: 54,  // Right Cmd
		0x70: 122, // F1
		0x71: 120, // F2
		0x72: 99,  // F3
		0x73: 118, // F4
		0x74: 96,  // F5
		0x75: 97,  // F6
		0x76: 98,  // F7
		0x77: 100, // F8
		0x78: 101, // F9
		0x79: 109, // F10
		0x7A: 103, // F11
		0x7B: 111, // F12
		0xBA: 41,  // ;
		0xBB: 24,  // =
		0xBC: 43,  // ,
		0xBD: 27,  // -
		0xBE: 47,  // .
		0xBF: 44,  // /
		0xC0: 50,  // `
		0xDB: 33,  // [
		0xDC: 42,  // \
		0xDD: 30,  // ]
		0xDE: 39,  // '
		0x41: 0,   // A
		0x42: 11,  // B
		0x43: 8,   // C
		0x44: 2,   // D
		0x45: 14,  // E
		0x46: 3,   // F
		0x47: 5,   // G
		0x48: 4,   // H
		0x49: 34,  // I
		0x4A: 38,  // J
		0x4B: 40,  // K
		0x4C: 37,  // L
		0x4D: 46,  // M
		0x4E: 45,  // N
		0x4F: 31,  // O
		0x50: 35,  // P
		0x51: 12,  // Q
		0x52: 15,  // R
		0x53: 1,   // S
		0x54: 17,  // T
		0x55: 32,  // U
		0x56: 9,   // V
		0x57: 13,  // W
		0x58: 7,   // X
		0x59: 16,  // Y
		0x5A: 6,   // Z
		0x30: 29,  // 0
		0x31: 18,  // 1
		0x32: 19,  // 2
		0x33: 20,  // 3
		0x34: 21,  // 4
		0x35: 23,  // 5
		0x36: 22,  // 6
		0x37: 26,  // 7
		0x38: 28,  // 8
		0x39: 25,  // 9
		// Numpad keys
		0x60: 82, // Numpad 0
		0x61: 83, // Numpad 1
		0x62: 84, // Numpad 2
		0x63: 85, // Numpad 3
		0x64: 86, // Numpad 4
		0x65: 87, // Numpad 5
		0x66: 88, // Numpad 6
		0x67: 89, // Numpad 7
		0x68: 91, // Numpad 8
		0x69: 92, // Numpad 9
		0x6A: 67, // Numpad *
		0x6B: 69, // Numpad +
		0x6D: 78, // Numpad -
		0x6E: 65, // Numpad .
		0x6F: 75, // Numpad /
		0x90: 71, // NumLock / Clear
		// Left/Right modifier variants
		0xA0: 56, // LShift
		0xA1: 60, // RShift
		0xA2: 59, // LCtrl
		0xA3: 62, // RCtrl
		0xA4: 58, // LAlt/Option
		0xA5: 61, // RAlt/Option
	}
	kc, ok := m[vk]
	return kc, ok
}

func ReadClipboardImagePNG() ([]byte, bool) {
	macClipCache.mu.Lock()
	defer macClipCache.mu.Unlock()
	cnt := int64(C.xdesk_mac_clipboard_change_count())
	if macClipCache.imgValid && macClipCache.imgCount == cnt {
		if len(macClipCache.img) == 0 {
			return nil, false
		}
		out := make([]byte, len(macClipCache.img))
		copy(out, macClipCache.img)
		return out, true
	}

	var outLen C.int
	ptr := C.xdesk_mac_clipboard_read_png(C.int(clipboardImageMaxBytes), &outLen)
	var data []byte
	if ptr != nil && outLen > 0 {
		data = C.GoBytes(unsafe.Pointer(ptr), outLen)
	}
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
	afterCnt := int64(C.xdesk_mac_clipboard_change_count())
	if afterCnt == cnt {
		macClipCache.imgCount = cnt
		macClipCache.imgValid = true
		macClipCache.img = data
	}
	if len(data) == 0 {
		return nil, false
	}
	out := make([]byte, len(data))
	copy(out, data)
	return out, true
}

func WriteClipboardImagePNG(pngBytes []byte) bool {
	if len(pngBytes) == 0 || len(pngBytes) > clipboardImageMaxBytes {
		return false
	}
	macClipCache.mu.Lock()
	defer macClipCache.mu.Unlock()
	ok := C.xdesk_mac_clipboard_write_png((*C.uint8_t)(unsafe.Pointer(&pngBytes[0])), C.int(len(pngBytes))) != 0
	if !ok {
		return false
	}
	cnt := int64(C.xdesk_mac_clipboard_change_count())
	cp := make([]byte, len(pngBytes))
	copy(cp, pngBytes)
	macClipCache.imgCount = cnt
	macClipCache.imgValid = true
	macClipCache.img = cp
	return true
}
