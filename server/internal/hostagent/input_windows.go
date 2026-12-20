//go:build windows

package hostagent

import (
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	cursorShowing            = 0x00000001
	inputMouse               = 0
	inputKeyboard            = 1
	mouseEventMove           = 0x0001
	mouseEventLeftDown       = 0x0002
	mouseEventLeftUp         = 0x0004
	mouseEventRightDn        = 0x0008
	mouseEventRightUp        = 0x0010
	mouseEventMidDown        = 0x0020
	mouseEventMidUp          = 0x0040
	mouseEventXDown          = 0x0080
	mouseEventXUp            = 0x0100
	mouseEventWheel          = 0x0800
	mouseEventHWheel         = 0x1000
	mouseEventMoveNoCoalesce = 0x2000
	mouseEventAbsolute       = 0x8000
	xButton1                 = 0x0001
	xButton2                 = 0x0002
	keyeventfExtendedKey     = 0x0001
	keyeventfKeyup           = 0x0002
	keyeventfUnicode         = 0x0004
)

type mouseInput struct {
	Dx          int32
	Dy          int32
	MouseData   uint32
	DwFlags     uint32
	Time        uint32
	_           uint32
	DwExtraInfo uintptr
}

type mouseInputStruct struct {
	Type uint32
	_    uint32
	Mi   mouseInput
}

type keybdInput struct {
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	_           uint32
	DwExtraInfo uintptr
}

type keybdInputStruct struct {
	Type uint32
	_    uint32
	Ki   keybdInput
	_    uint64
}

var (
	warpMu       sync.Mutex
	warpPrevX    int32
	warpPrevY    int32
	warpHasPrev  bool
	warpHits     int
	warpLastHit  time.Time
	warpLastMove time.Time

	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
)

func detectCenterWarp(x, y int32) bool {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return false
	}
	var wrc rect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wrc))); r == 0 {
		return false
	}
	w := wrc.Right - wrc.Left
	h := wrc.Bottom - wrc.Top
	if w < 100 || h < 100 {
		return false
	}
	cx := wrc.Left + w/2
	cy := wrc.Top + h/2

	absI32 := func(v int32) int32 {
		if v < 0 {
			return -v
		}
		return v
	}

	now := time.Now()
	warpMu.Lock()
	defer warpMu.Unlock()

	if warpHasPrev {
		prevDist := max(absI32(warpPrevX-cx), absI32(warpPrevY-cy))
		currDist := max(absI32(x-cx), absI32(y-cy))
		// 3D camera warps snap back near window center (<=4px) after moving away (>=12px).
		if prevDist >= 12 && currDist <= 4 {
			if now.Sub(warpLastHit) > 600*time.Millisecond {
				warpHits = 1
			} else {
				warpHits++
			}
			warpLastHit = now
		} else if prevDist >= 12 && currDist >= 12 {
			warpLastMove = now
			if !warpLastHit.IsZero() && warpLastMove.Sub(warpLastHit) > 250*time.Millisecond {
				warpHits = 0
			}
		}
	}
	warpPrevX = x
	warpPrevY = y
	warpHasPrev = true

	if warpHits >= 2 && now.Sub(warpLastHit) <= 600*time.Millisecond {
		return true
	}
	return false
}

func SampleCursor() CursorSample {
	ci := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	r1, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci)))
	showing := true
	if r1 != 0 {
		showing = (ci.Flags & cursorShowing) != 0
	}

	var rc rect
	r2, _, _ := procGetClipCursor.Call(uintptr(unsafe.Pointer(&rc)))
	clippedTiny := false
	clippedWindow := false
	if r2 != 0 {
		w := rc.Right - rc.Left
		if w < 0 {
			w = -w
		}
		h := rc.Bottom - rc.Top
		if h < 0 {
			h = -h
		}
		clippedTiny = w > 0 && h > 0 && w <= 16 && h <= 16
		vw, _, _ := procGetSystemMetrics.Call(78) // SM_CXVIRTUALSCREEN
		vh, _, _ := procGetSystemMetrics.Call(79) // SM_CYVIRTUALSCREEN
		if vw > 0 && vh > 0 && w > 0 && h > 0 && (int32(vw)-w > 4 || int32(vh)-h > 4) {
			clippedWindow = true
		}
	}

	if hwnd, _, _ := procGetForegroundWindow.Call(); hwnd != 0 {
		if r, _, _ := procIsHungAppWindow.Call(hwnd); r != 0 {
			if clippedTiny {
				_, _, _ = procClipCursor.Call(0)
			}
			warpMu.Lock()
			warpHasPrev = false
			warpHits = 0
			warpMu.Unlock()
			return CursorSample{
				CursorShowing:      true,
				ClippedTinyRect:    false,
				ClippedWindow:      false,
				CenterWarpDetected: false,
				X:                  int(ci.PtScreenPos.X),
				Y:                  int(ci.PtScreenPos.Y),
			}
		}
	}

	centerWarp := detectCenterWarp(ci.PtScreenPos.X, ci.PtScreenPos.Y)
	transparent := false
	if showing {
		if img, ok := CaptureCursorImage(); ok && img.Empty {
			transparent = true
		}
	}

	return CursorSample{
		CursorShowing:      showing,
		ClippedTinyRect:    clippedTiny,
		ClippedWindow:      clippedWindow,
		CenterWarpDetected: centerWarp,
		TransparentCursor:  transparent,
		X:                  int(ci.PtScreenPos.X),
		Y:                  int(ci.PtScreenPos.Y),
	}
}

func InjectMouseRelative(dx, dy int) {
	in := mouseInputStruct{
		Type: inputMouse,
		Mi: mouseInput{
			Dx:      int32(dx),
			Dy:      int32(dy),
			DwFlags: mouseEventMove | mouseEventMoveNoCoalesce,
		},
	}
	withInputDesktop(func() {
		_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	})
}

func InjectMouseButton(button int, down bool) {
	var flags uint32
	var mouseData uint32
	switch button {
	case 0:
		if down {
			flags = mouseEventLeftDown
		} else {
			flags = mouseEventLeftUp
		}
	case 1:
		if down {
			flags = mouseEventMidDown
		} else {
			flags = mouseEventMidUp
		}
	case 2:
		if down {
			flags = mouseEventRightDn
		} else {
			flags = mouseEventRightUp
		}
	case 3:
		mouseData = xButton1
		if down {
			flags = mouseEventXDown
		} else {
			flags = mouseEventXUp
		}
	case 4:
		mouseData = xButton2
		if down {
			flags = mouseEventXDown
		} else {
			flags = mouseEventXUp
		}
	default:
		return
	}
	in := mouseInputStruct{
		Type: inputMouse,
		Mi: mouseInput{
			MouseData: mouseData,
			DwFlags:   flags,
		},
	}
	withInputDesktop(func() {
		_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	})
}

func InjectMouseWheel(delta int) {
	InjectMouseWheelXY(0, delta)
}

func InjectMouseWheelXY(dx, dy int) {
	if dx == 0 && dy == 0 {
		return
	}
	withInputDesktop(func() {
		if dy != 0 {
			in := mouseInputStruct{
				Type: inputMouse,
				Mi: mouseInput{
					MouseData: uint32(int32(dy)),
					DwFlags:   mouseEventWheel,
				},
			}
			_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
		}
		if dx != 0 {
			in := mouseInputStruct{
				Type: inputMouse,
				Mi: mouseInput{
					MouseData: uint32(int32(dx)),
					DwFlags:   mouseEventHWheel,
				},
			}
			_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
		}
	})
}

func isExtendedVK(vk uint16) bool {
	switch vk {
	case 0x21, 0x22, 0x23, 0x24, // PageUp, PageDown, End, Home
		0x25, 0x26, 0x27, 0x28, // Arrow keys
		0x2C, 0x2D, 0x2E, // PrintScreen, Insert, Delete
		0x5B, 0x5C, 0x5D, // LWin, RWin, Apps
		0x6F,       // Numpad Divide
		0x90,       // NumLock
		0xA3, 0xA5: // RControl, RMenu
		return true
	}
	return false
}

func InjectKey(vk uint16, down bool) {
	var flags uint32
	if !down {
		flags = keyeventfKeyup
	}
	if isExtendedVK(vk) {
		flags |= keyeventfExtendedKey
	}
	scan, _, _ := procMapVirtualKeyW.Call(uintptr(vk), 0)
	in := keybdInputStruct{
		Type: inputKeyboard,
		Ki: keybdInput{
			WVk:     vk,
			WScan:   uint16(scan),
			DwFlags: flags,
		},
	}
	withInputDesktop(func() {
		_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	})
}

var winTypeTextMu sync.Mutex

// InjectText types arbitrary Unicode text as keystrokes via KEYEVENTF_UNICODE.
func InjectText(text string) {
	winTypeTextMu.Lock()
	defer winTypeTextMu.Unlock()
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
			inputs := make([]keybdInputStruct, 0, len(units)*2)
			for _, u := range units {
				inputs = append(inputs, keybdInputStruct{
					Type: inputKeyboard,
					Ki:   keybdInput{WScan: u, DwFlags: keyeventfUnicode},
				})
			}
			for _, u := range units {
				inputs = append(inputs, keybdInputStruct{
					Type: inputKeyboard,
					Ki:   keybdInput{WScan: u, DwFlags: keyeventfUnicode | keyeventfKeyup},
				})
			}
			if len(inputs) > 0 {
				withInputDesktop(func() {
					_, _, _ = procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
				})
			}
		}
		time.Sleep(4 * time.Millisecond)
	}
}

func isVKDown(vk uint16) bool {
	st, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return (uint16(st) & 0x8000) != 0
}

func ResetInputState() {
	_, _, _ = procClipCursor.Call(0)
	for _, vk := range []uint16{0x10, 0x11, 0x12, 0x5B, 0x5C, 0xA0, 0xA1, 0xA2, 0xA3, 0xA4, 0xA5} {
		if isVKDown(vk) {
			InjectKey(vk, false)
		}
	}
	// Only release mouse buttons that are actually held down; a stray RIGHTUP pops up context menus on Windows.
	btnVK := [5]uint16{0x01, 0x04, 0x02, 0x05, 0x06}
	for btn, vk := range btnVK {
		if isVKDown(vk) {
			InjectMouseButton(btn, false)
		}
	}
	warpMu.Lock()
	warpHasPrev = false
	warpHits = 0
	warpLastHit = time.Time{}
	warpLastMove = time.Time{}
	warpMu.Unlock()
}
