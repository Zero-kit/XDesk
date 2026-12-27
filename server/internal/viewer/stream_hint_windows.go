package viewer

import (
	"syscall"
	"unsafe"
)

const wmAppStreamHint = 0x8009

var (
	winStreamHintWindow uintptr
	winStreamHintHover  bool
	winStreamHintBorder bool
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
	winStreamHintBorder = applyWinPopupBorder(hwnd, uint32(winPalette(true).PillBorder))
	positionWinStreamHint()
	winStreamHintTimer.Call(hwnd, 1, 8000, 0)
}

func positionWinStreamHint() {
	if winStreamHintWindow == 0 {
		return
	}
	winUI.mu.Lock()
	video := winUI.videoHwnd
	fullscreen := winUI.fullscreen
	winUI.mu.Unlock()
	var rc winRect
	if ok, _, _ := procGetWindowRect.Call(video, uintptr(unsafe.Pointer(&rc))); ok == 0 {
		return
	}
	bounds, visible := winHintBounds(rc, winMonitorBounds(video, fullscreen), winDPI(video))
	if !visible {
		procShowWindow.Call(winStreamHintWindow, 0)
		return
	}
	procSetWindowPos.Call(winStreamHintWindow, 0, uintptr(bounds.Left), uintptr(bounds.Top),
		uintptr(bounds.Right-bounds.Left), uintptr(bounds.Bottom-bounds.Top), 0x0010|0x0040)
}

func winStreamHintButtonBounds(rc winRect, dpi int32) winRect {
	return winRect{
		Left: rc.Right - scaleDPI(76, dpi), Top: scaleDPI(6, dpi),
		Right: rc.Right - scaleDPI(8, dpi), Bottom: rc.Bottom - scaleDPI(6, dpi),
	}
}

func winStreamHintButtonContains(hwnd, lParam uintptr) bool {
	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	x := int32(int16(lParam & 0xffff))
	y := int32(int16(lParam >> 16))
	return ptInRect(winStreamHintButtonBounds(rc, winDPI(hwnd)), x, y)
}

func winStreamHintProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case 0x0021: // WM_MOUSEACTIVATE
		return 3 // MA_NOACTIVATE
	case 0x0113: // WM_TIMER
		procDestroyWindow.Call(hwnd)
		return 0
	case wmLButtonUp:
		if winStreamHintButtonContains(hwnd, lParam) {
			procDestroyWindow.Call(hwnd)
		}
		return 0
	case wmMouseMove:
		hover := winStreamHintButtonContains(hwnd, lParam)
		if hover != winStreamHintHover {
			winStreamHintHover = hover
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		tracking := trackMouseEventStruct{
			CbSize:    uint32(unsafe.Sizeof(trackMouseEventStruct{})),
			DwFlags:   0x00000002,
			HwndTrack: hwnd,
		}
		procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tracking)))
		return 0
	case wmMouseLeave:
		winStreamHintHover = false
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmDestroy:
		winStreamHintHover = false
		winStreamHintBorder = false
		winStreamHintWindow = 0
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		var ps paintStruct
		dc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if dc == 0 {
			return 0
		}
		defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		var rc winRect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
			return 0
		}
		palette := winPalette(true)
		dpi := winDPI(hwnd)
		sc := func(n int32) int32 { return scaleDPI(n, dpi) }
		if !beginWinChrome(dc, rc, palette.BarBg) {
			fillWinChromeRect(dc, rc, palette.BarBg)
		}
		if !winStreamHintBorder {
			drawWinRoundBox(dc, rc, sc(8), palette.BarBg, palette.PillBorder, true)
		}
		font := makeWinFont(sc(13), 400, "Microsoft YaHei UI")
		oldFont, _, _ := procSelectObject.Call(dc, font)
		defer func() {
			procSelectObject.Call(dc, oldFont)
			procDeleteObject.Call(font)
		}()
		procSetBkMode.Call(dc, 1)
		button := winStreamHintButtonBounds(rc, dpi)
		buttonBackground := palette.ConfirmBtnBg
		if winStreamHintHover {
			buttonBackground = palette.ConfirmBtnHover
		}
		drawWinRoundBox(dc, button, sc(6), buttonBackground, palette.PillBorder, true)
		fg := palette.TextMain
		drawWinText(dc, Localized("移至顶部显示工具栏 · F11 全屏", "Move to the top for the toolbar · F11 full screen"),
			winRect{Left: sc(12), Right: button.Left - sc(6), Bottom: rc.Bottom}, fg, dtSingleLine|dtVCenter|dtEndEllipsis|dtNoPrefix)
		drawWinText(dc, Localized("知道了", "Got it"), button, fg, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
		endWinChrome(dc, hwnd)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}
