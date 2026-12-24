package viewer

import (
	"syscall"
	"unsafe"
)

const wmAppStreamHint = 0x8009

var (
	winStreamHintWindow uintptr
	winStreamHintClass  = "XDeskStreamHint"
	winStreamHintTimer  = user32DLL.NewProc("SetTimer")
)

func ShowNativeStreamHint() {
	winUI.mu.Lock()
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppStreamHint, 0, 0)
	}
}

func showWinStreamHint(owner uintptr) {
	if winStreamHintWindow != 0 {
		return
	}
	instance, _, _ := procGetModuleHandleW.Call(0)
	class := utf16Ptr(winStreamHintClass)
	cursor, _, _ := procLoadCursorW.Call(0, 32512)
	wc := wndClassExW{
		Size: uint32(unsafe.Sizeof(wndClassExW{})), WndProc: syscall.NewCallback(winStreamHintProc),
		Instance: instance, ClassName: class, Cursor: cursor,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, _ := procCreateWindowExW.Call(wsExLayered|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(class)), 0, wsPopup, 0, 0, 0, 0, owner, 0, instance, 0)
	if hwnd == 0 {
		return
	}
	winStreamHintWindow = hwnd
	procSetLayeredWindowAttributes.Call(hwnd, 0, 236, lwaAlpha)
	if procDwmSetWindowAttribute.Find() == nil {
		corner := int32(2)
		procDwmSetWindowAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&corner)), 4)
	}
	positionWinStreamHint()
	winStreamHintTimer.Call(hwnd, 1, 8000, 0)
}

func positionWinStreamHint() {
	if winStreamHintWindow == 0 {
		return
	}
	winUI.mu.Lock()
	video := winUI.videoHwnd
	winUI.mu.Unlock()
	var rc winRect
	if ok, _, _ := procGetWindowRect.Call(video, uintptr(unsafe.Pointer(&rc))); ok == 0 {
		return
	}
	dpi := winDPI(video)
	width := min(scaleDPI(475, dpi), rc.Right-rc.Left-scaleDPI(24, dpi))
	height := scaleDPI(40, dpi)
	if width < scaleDPI(220, dpi) || rc.Bottom-rc.Top < height*2 {
		procShowWindow.Call(winStreamHintWindow, 0)
		return
	}
	x := rc.Left + (rc.Right-rc.Left-width)/2
	y := rc.Bottom - height - scaleDPI(16, dpi)
	procSetWindowPos.Call(winStreamHintWindow, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0x0010|0x0040)
}

func winStreamHintProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case 0x0021: // WM_MOUSEACTIVATE
		return 3 // MA_NOACTIVATE
	case 0x0113: // WM_TIMER
		procDestroyWindow.Call(hwnd)
		return 0
	case wmLButtonUp:
		var rc winRect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		x := int32(int16(lParam & 0xffff))
		if x >= rc.Right-scaleDPI(77, winDPI(hwnd)) {
			procDestroyWindow.Call(hwnd)
		}
		return 0
	case wmDestroy:
		winStreamHintWindow = 0
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		var ps paintStruct
		dc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		var rc winRect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		fillWinChromeRect(dc, rc, rgbColor(24, 24, 27))
		dpi := winDPI(hwnd)
		sc := func(n int32) int32 { return scaleDPI(n, dpi) }
		font := makeWinFont(sc(13), 400, "Microsoft YaHei UI")
		oldFont, _, _ := procSelectObject.Call(dc, font)
		defer func() {
			procSelectObject.Call(dc, oldFont)
			procDeleteObject.Call(font)
		}()
		procSetBkMode.Call(dc, 1)
		button := winRect{Left: rc.Right - sc(76), Top: sc(6), Right: rc.Right - sc(8), Bottom: rc.Bottom - sc(6)}
		drawWinRoundBox(dc, button, sc(6), rgbColor(39, 39, 42), rgbColor(63, 63, 70), true)
		fg := rgbColor(244, 244, 245)
		drawWinText(dc, Localized("移至顶部显示工具栏 · F11 全屏", "Move to the top for the toolbar · F11 full screen"),
			winRect{Left: sc(12), Right: button.Left - sc(6), Bottom: rc.Bottom}, fg, dtSingleLine|dtVCenter|dtEndEllipsis|dtNoPrefix)
		drawWinText(dc, Localized("知道了", "Got it"), button, fg, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}
