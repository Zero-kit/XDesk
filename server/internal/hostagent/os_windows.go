//go:build windows

package hostagent

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"hash/crc32"
	"image"
	"image/png"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	gdi32                   = syscall.NewLazyDLL("gdi32.dll")
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procGetCursorInfo       = user32.NewProc("GetCursorInfo")
	procGetClipCursor       = user32.NewProc("GetClipCursor")
	procClipCursor          = user32.NewProc("ClipCursor")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procIsHungAppWindow     = user32.NewProc("IsHungAppWindow")
	procGetIconInfo         = user32.NewProc("GetIconInfo")
	procSendInput           = user32.NewProc("SendInput")
	procMapVirtualKeyW      = user32.NewProc("MapVirtualKeyW")
	procLockWorkStation     = user32.NewProc("LockWorkStation")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procEnumDisplaySettings = user32.NewProc("EnumDisplaySettingsW")
	procLoadCursorW         = user32.NewProc("LoadCursorW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procOpenClipboard       = user32.NewProc("OpenClipboard")
	procCloseClipboard      = user32.NewProc("CloseClipboard")
	procEmptyClipboard      = user32.NewProc("EmptyClipboard")
	procGetClipboardData         = user32.NewProc("GetClipboardData")
	procSetClipboardData         = user32.NewProc("SetClipboardData")
	procRegisterClipboardFormatW = user32.NewProc("RegisterClipboardFormatW")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procGetObjectW          = gdi32.NewProc("GetObjectW")
	procGetDIBits           = gdi32.NewProc("GetDIBits")
	procGlobalSize          = kernel32.NewProc("GlobalSize")
	procGlobalAlloc         = kernel32.NewProc("GlobalAlloc")
	procGlobalFree          = kernel32.NewProc("GlobalFree")
	procGlobalLock          = kernel32.NewProc("GlobalLock")
	procGlobalUnlock        = kernel32.NewProc("GlobalUnlock")
)

type devModeW struct {
	DmDeviceName         [32]uint16
	DmSpecVersion        uint16
	DmDriverVersion      uint16
	DmSize               uint16
	DmDriverExtra        uint16
	DmFields             uint32
	DmPositionX          int32
	DmPositionY          int32
	DmDisplayOrientation uint32
	DmDisplayFixedOutput uint32
	DmColor              int16
	DmDuplex             int16
	DmYResolution        int16
	DmTTOption           int16
	DmCollate            int16
	DmFormName           [32]uint16
	DmLogPixels          uint16
	DmBitsPerPel         uint32
	DmPelsWidth          uint32
	DmPelsHeight         uint32
	DmDisplayFlags       uint32
	DmDisplayFrequency   uint32
	DmICMMethod          uint32
	DmICMIntent          uint32
	DmMediaType          uint32
	DmDitherType         uint32
	DmReserved1          uint32
	DmReserved2          uint32
	DmPanningWidth       uint32
	DmPanningHeight      uint32
}

const (
	cursorShowing      = 0x00000001
	inputMouse         = 0
	inputKeyboard      = 1
	mouseEventMove     = 0x0001
	mouseEventLeftDown = 0x0002
	mouseEventLeftUp   = 0x0004
	mouseEventRightDn  = 0x0008
	mouseEventRightUp  = 0x0010
	mouseEventMidDown    = 0x0020
	mouseEventMidUp      = 0x0040
	mouseEventXDown      = 0x0080
	mouseEventXUp        = 0x0100
	mouseEventWheel      = 0x0800
	mouseEventHWheel         = 0x1000
	mouseEventMoveNoCoalesce = 0x2000
	mouseEventAbsolute       = 0x8000
	xButton1             = 0x0001
	xButton2             = 0x0002
	keyeventfExtendedKey = 0x0001
	keyeventfKeyup       = 0x0002
)

type point struct {
	X int32
	Y int32
}

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type cursorInfo struct {
	CbSize      uint32
	Flags       uint32
	HCursor     uintptr
	PtScreenPos point
}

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

func LockWorkstation() {
	if lockActiveUserWorkstation() {
		return
	}
	_, _, _ = procLockWorkStation.Call()
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type bitmapInfoStruct struct {
	BmType       int32
	BmWidth      int32
	BmHeight     int32
	BmWidthBytes int32
	BmPlanes     uint16
	BmBitsPixel  uint16
	BmBits       uintptr
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

var (
	cursorImgMu   sync.Mutex
	lastHCursor   uintptr
	lastCursorImg CursorImage
	lastCursorOk  bool
)

func CaptureCursorImage() (CursorImage, bool) {
	ci := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	if r, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.HCursor == 0 {
		return CursorImage{}, false
	}
	cursorImgMu.Lock()
	if ci.HCursor == lastHCursor {
		img, ok := lastCursorImg, lastCursorOk
		cursorImgMu.Unlock()
		return img, ok
	}
	cursorImgMu.Unlock()

	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(ci.HCursor, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return CursorImage{}, false
	}
	defer func() {
		if ii.HbmMask != 0 {
			_, _, _ = procDeleteObject.Call(ii.HbmMask)
		}
		if ii.HbmColor != 0 {
			_, _, _ = procDeleteObject.Call(ii.HbmColor)
		}
	}()
	if ii.HbmColor == 0 {
		// Monochrome cursor (e.g. I-beam XOR mask) — fall back to shape string.
		cursorImgMu.Lock()
		lastHCursor = ci.HCursor
		lastCursorImg = CursorImage{}
		lastCursorOk = false
		cursorImgMu.Unlock()
		return CursorImage{}, false
	}

	var bm bitmapInfoStruct
	if r, _, _ := procGetObjectW.Call(ii.HbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 {
		return CursorImage{}, false
	}
	w, h := int(bm.BmWidth), int(bm.BmHeight)
	if w <= 0 || h <= 0 || w > 128 || h > 128 {
		return CursorImage{}, false
	}

	hdc, _, _ := procCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return CursorImage{}, false
	}
	defer func() { _, _, _ = procDeleteDC.Call(hdc) }()

	bih := bitmapInfoHeader{
		BiSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:    int32(w),
		BiHeight:   int32(-h), // top-down DIB
		BiPlanes:   1,
		BiBitCount: 32,
	}
	buf := make([]byte, w*h*4)
	if r, _, _ := procGetDIBits.Call(hdc, ii.HbmColor, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bih)), 0); r == 0 {
		return CursorImage{}, false
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	hasVisible := false
	hasAnyColor := false
	for i := 0; i < len(buf); i += 4 {
		b, g, r, a := buf[i], buf[i+1], buf[i+2], buf[i+3]
		if a > 0 {
			hasVisible = true
		}
		if r > 0 || g > 0 || b > 0 {
			hasAnyColor = true
		}
		img.Pix[i] = r
		img.Pix[i+1] = g
		img.Pix[i+2] = b
		img.Pix[i+3] = a
	}

	// Only treat a cursor as transparent when both alpha and RGB are completely zero;
	// legacy masked cursors store RGB with alpha=0 and must not trigger 3D lock.
	out := CursorImage{
		HotX:  int(ii.XHotspot),
		HotY:  int(ii.YHotspot),
		W:     w,
		H:     h,
		Empty: !hasVisible && !hasAnyColor,
	}
	if hasVisible {
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, img); err != nil {
			return CursorImage{}, false
		}
		sum := sha256.Sum256(pngBuf.Bytes())
		out.PNG = base64.StdEncoding.EncodeToString(pngBuf.Bytes())
		out.Hash = hex.EncodeToString(sum[:8])
	}

	cursorImgMu.Lock()
	lastHCursor = ci.HCursor
	lastCursorImg = out
	lastCursorOk = true
	cursorImgMu.Unlock()
	return out, true
}

var procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")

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

func CurrentCursorShape() string {
	ci := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	r1, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci)))
	if r1 == 0 || ci.HCursor == 0 {
		return "default"
	}
	load := func(id uintptr) uintptr {
		h, _, _ := procLoadCursorW.Call(0, id)
		return h
	}
	switch ci.HCursor {
	case load(32513): // IDC_IBEAM
		return "text"
	case load(32649): // IDC_HAND
		return "pointer"
	case load(32515): // IDC_CROSS
		return "crosshair"
	case load(32644): // IDC_SIZEWE
		return "ew-resize"
	case load(32645): // IDC_SIZENS
		return "ns-resize"
	case load(32642): // IDC_SIZENWSE
		return "nwse-resize"
	case load(32643): // IDC_SIZENESW
		return "nesw-resize"
	case load(32646): // IDC_SIZEALL
		return "move"
	case load(32514): // IDC_WAIT
		return "wait"
	default:
		return "default"
	}
}

// EnumDisplayDevices reports the display adapter, which can differ from the
// encoding GPU on a hybrid notebook.
func displayGPU() string {
	enum := user32.NewProc("EnumDisplayDevicesW")
	var d struct {
		Size        uint32
		Name        [32]uint16
		Description [128]uint16
		Flags       uint32
		ID, Key     [128]uint16
	}
	for i := uintptr(0); ; i++ {
		d.Size = uint32(unsafe.Sizeof(d))
		if ok, _, _ := enum.Call(0, i, uintptr(unsafe.Pointer(&d)), 0); ok == 0 {
			return ""
		}
		if d.Flags&4 != 0 {
			return syscall.UTF16ToString(d.Description[:])
		}
	}
}

func PrimaryScreenInfo() (int, int) {
	w, _, _ := procGetSystemMetrics.Call(0)
	h, _, _ := procGetSystemMetrics.Call(1)
	if w == 0 || h == 0 {
		return 0, 0
	}
	return int(w), int(h)
}

func PrimaryRefreshRate() int {
	var dm devModeW
	dm.DmSize = uint16(unsafe.Sizeof(dm))
	const enumCurrentSettings = ^uintptr(0) // (DWORD)-1
	r, _, _ := procEnumDisplaySettings.Call(0, enumCurrentSettings, uintptr(unsafe.Pointer(&dm)))
	if r != 0 && dm.DmDisplayFrequency >= 30 && dm.DmDisplayFrequency <= 500 {
		return int(dm.DmDisplayFrequency)
	}
	return 0
}

// PrimaryDisplayOrientation returns Windows DMDO_* orientation (0=0, 1=90, 2=180, 3=270).
func PrimaryDisplayOrientation() uint32 {
	var dm devModeW
	dm.DmSize = uint16(unsafe.Sizeof(dm))
	const enumCurrentSettings = ^uintptr(0) // (DWORD)-1
	r, _, _ := procEnumDisplaySettings.Call(0, enumCurrentSettings, uintptr(unsafe.Pointer(&dm)))
	if r != 0 {
		return dm.DmDisplayOrientation
	}
	return 0
}

var (
	winVDDMu     sync.Mutex
	winVDDAdded  bool
)

func findWindowsVirtualDisplayID() uint32 {
	enum := user32.NewProc("EnumDisplayDevicesW")
	var d struct {
		Size        uint32
		Name        [32]uint16
		Description [128]uint16
		Flags       uint32
		ID, Key     [128]uint16
	}
	for i := uintptr(0); ; i++ {
		d.Size = uint32(unsafe.Sizeof(d))
		if ok, _, _ := enum.Call(0, i, uintptr(unsafe.Pointer(&d)), 0); ok == 0 {
			return 0
		}
		// DISPLAY_DEVICE_ATTACHED_TO_DESKTOP = 0x1
		if d.Flags&1 == 0 {
			continue
		}
		desc := strings.ToLower(syscall.UTF16ToString(d.Description[:]))
		if strings.Contains(desc, "virtual display") ||
			strings.Contains(desc, "mttvdd") ||
			strings.Contains(desc, "sudovda") ||
			strings.Contains(desc, "iddsample") ||
			strings.Contains(desc, "parsec virtual") ||
			strings.Contains(desc, "rustdesk") {
			name := syscall.UTF16ToString(d.Name[:])
			id := crc32.ChecksumIEEE([]byte(name))
			if id == 0 {
				id = 1
			}
			return id
		}
	}
}

func sendVDDPipeCommand(cmd string) bool {
	pipeName, err := syscall.UTF16PtrFromString(`\\.\pipe\MTTVirtualDisplayPipe`)
	if err != nil {
		return false
	}
	h, err := syscall.CreateFile(
		pipeName,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, nil, syscall.OPEN_EXISTING, 0, 0,
	)
	if err != nil || h == syscall.InvalidHandle {
		return false
	}
	defer syscall.CloseHandle(h)
	var written uint32
	err = syscall.WriteFile(h, []byte(cmd), &written, nil)
	return err == nil && written > 0
}

// SetVirtualDisplay detects an installed Windows Virtual Display Driver (VDD / SudoVDA / IddSample)
// and optionally attaches/removes a virtual monitor via the MTTVirtualDisplayPipe named pipe.
func SetVirtualDisplay(enabled bool, _, _, _ int) uint32 {
	winVDDMu.Lock()
	defer winVDDMu.Unlock()
	if !enabled {
		if winVDDAdded {
			_ = sendVDDPipeCommand("REMOVE\n")
			winVDDAdded = false
		}
		return 0
	}
	if id := findWindowsVirtualDisplayID(); id != 0 {
		return id
	}
	if sendVDDPipeCommand("ADD\n") {
		winVDDAdded = true
		for i := 0; i < 15; i++ {
			time.Sleep(100 * time.Millisecond)
			if id := findWindowsVirtualDisplayID(); id != 0 {
				return id
			}
		}
	}
	return 0
}

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

// runIsolatedClipboardThread runs fn on a dedicated OS thread that exits without
// UnlockOSThread so the thread (which creates a hidden STATIC HWND) is never reused
// by goroutines calling SetThreadDesktop(Winlogon).
func runIsolatedClipboardThread(fn func()) {
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)
		fn()
	}()
	<-done
}

func WriteClipboardText(text string) {
	u16, err := syscall.UTF16FromString(text)
	if err != nil || len(u16) == 0 {
		return
	}
	runIsolatedClipboardThread(func() {
		// EmptyClipboard needs a real owner for the following SetClipboardData.
		class, _ := syscall.UTF16PtrFromString("STATIC")
		const hwndMessage = ^uintptr(2)
		hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, 0, 0)
		if hwnd == 0 {
			return
		}
		defer procDestroyWindow.Call(hwnd)
		if r, _, _ := procOpenClipboard.Call(hwnd); r == 0 {
			return
		}
		defer procCloseClipboard.Call()

		byteLen := uintptr(len(u16) * 2)
		hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, byteLen)
		if hMem == 0 {
			return
		}
		ptr, _, _ := procGlobalLock.Call(hMem)
		if ptr == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
		copy(dst, u16)
		procGlobalUnlock.Call(hMem)

		if ok, _, _ := procEmptyClipboard.Call(); ok == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		// Ownership transfers to the system on success; free only on failure.
		if r, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem); r == 0 {
			procGlobalFree.Call(hMem)
		}
	})
}

func ReadClipboardText() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := procOpenClipboard.Call(0); r == 0 {
		return ""
	}
	defer procCloseClipboard.Call()

	hMem, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if hMem == 0 {
		return ""
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(hMem)

	size, _, _ := procGlobalSize.Call(hMem)
	maxChars := int(min(size/2, 256*1024))
	u16 := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), maxChars)
	n := 0
	for n < maxChars && u16[n] != 0 {
		n++
	}
	return string(utf16.Decode(u16[:n]))
}

func pngClipboardFormat() uintptr {
	name, _ := syscall.UTF16PtrFromString("PNG")
	fmtID, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(name)))
	return fmtID
}

func ReadClipboardImagePNG() ([]byte, bool) {
	fmtID := pngClipboardFormat()
	if fmtID == 0 {
		return nil, false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := procOpenClipboard.Call(0); r == 0 {
		return nil, false
	}
	defer procCloseClipboard.Call()
	hMem, _, _ := procGetClipboardData.Call(fmtID)
	if hMem == 0 {
		return nil, false
	}
	size, _, _ := procGlobalSize.Call(hMem)
	if size == 0 || size > clipboardImageMaxBytes {
		return nil, false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return nil, false
	}
	defer procGlobalUnlock.Call(hMem)
	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(size))
	out := make([]byte, len(src))
	copy(out, src)
	if len(out) < 8 || string(out[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, false
	}
	return out, true
}

func WriteClipboardImagePNG(pngBytes []byte) bool {
	if len(pngBytes) == 0 || len(pngBytes) > clipboardImageMaxBytes {
		return false
	}
	fmtID := pngClipboardFormat()
	if fmtID == 0 {
		return false
	}
	okOut := false
	runIsolatedClipboardThread(func() {
		class, _ := syscall.UTF16PtrFromString("STATIC")
		const hwndMessage = ^uintptr(2)
		hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, 0, 0)
		if hwnd == 0 {
			return
		}
		defer procDestroyWindow.Call(hwnd)
		if r, _, _ := procOpenClipboard.Call(hwnd); r == 0 {
			return
		}
		defer procCloseClipboard.Call()

		hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(pngBytes)))
		if hMem == 0 {
			return
		}
		ptr, _, _ := procGlobalLock.Call(hMem)
		if ptr == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(pngBytes))
		copy(dst, pngBytes)
		procGlobalUnlock.Call(hMem)

		if ok, _, _ := procEmptyClipboard.Call(); ok == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		if r, _, _ := procSetClipboardData.Call(fmtID, hMem); r == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		okOut = true
	})
	return okOut
}
