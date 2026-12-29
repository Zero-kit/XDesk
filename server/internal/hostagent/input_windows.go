//go:build windows

package hostagent

import (
	"image"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	hostinput "xdesk/server/internal/hostagent/input"
	"xdesk/server/internal/hostagent/winservice"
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

type cursorSampler struct{}

func (*cursorSampler) close() {}

func (*cursorSampler) read(displayID uint32, _ string) (hostinput.Observation, bool) {
	ci := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	if ok, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); ok == 0 {
		return hostinput.Observation{}, false
	}
	o := hostinput.Observation{CursorSample: hostinput.CursorSample{
		CursorShowing: ci.Flags&cursorShowing != 0,
		X:             int(ci.PtScreenPos.X),
		Y:             int(ci.PtScreenPos.Y),
	}}
	// Use the same DXGI desktop rectangle as injectMouseOnDisplay, including
	// outputs to the left of or above the primary display.
	if cache := outputCache.Load(); cache != nil {
		if d, ok := cache.outputs[displayID]; ok {
			o.Bounds = image.Rect(d.Left, d.Top, d.Left+d.Width, d.Top+d.Height)
		}
	}
	o.WarpTarget = o.Bounds
	if hwnd, _, _ := procGetForegroundWindow.Call(); hwnd != 0 {
		if hung, _, _ := procIsHungAppWindow.Call(hwnd); hung != 0 {
			o.CursorShowing = true
			o.WarpTarget = image.Rectangle{}
			return o, true
		}
		var win rect
		if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&win))); ok != 0 {
			o.WarpTarget = image.Rect(int(win.Left), int(win.Top), int(win.Right), int(win.Bottom))
		}
	}
	var rc rect
	if ok, _, _ := procGetClipCursor.Call(uintptr(unsafe.Pointer(&rc))); ok != 0 {
		w, h := rc.Right-rc.Left, rc.Bottom-rc.Top
		if w > 0 && h > 0 {
			o.ClippedTinyRect = w <= 16 && h <= 16
			vw, _, _ := procGetSystemMetrics.Call(78) // SM_CXVIRTUALSCREEN
			vh, _, _ := procGetSystemMetrics.Call(79) // SM_CYVIRTUALSCREEN
			o.ClippedWindow = vw > 0 && vh > 0 && (int32(vw)-w > 4 || int32(vh)-h > 4)
		}
	}
	if o.CursorShowing && ci.HCursor != 0 {
		o.Image, _ = captureCursorImage(ci.HCursor)
		o.Shape = cursorShape(ci.HCursor)
	}
	return o, true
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
	winservice.WithInputDesktop(func() {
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
	winservice.WithInputDesktop(func() {
		_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	})
}

func InjectMouseWheelXY(dx, dy int) {
	if dx == 0 && dy == 0 {
		return
	}
	winservice.WithInputDesktop(func() {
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
	winservice.WithInputDesktop(func() {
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
		case '\r':
			continue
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
				winservice.WithInputDesktop(func() {
					_, _, _ = procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
				})
			}
		}
		time.Sleep(4 * time.Millisecond)
	}
}

// Held controls are released by their owning sessions. A machine-wide
// keyboard scan would also release keys held by the local user.
func ResetInputState() {
	_, _, _ = procClipCursor.Call(0)
}
