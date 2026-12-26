//go:build windows

package viewer

import (
	"sync"
	"syscall"
	"unsafe"
)

var winBarClassOnce sync.Once

// Wheel messages can go to the focused owner. Unlike button messages their
// coordinates are in screen space, including negative monitor positions.
func winBarWheel(bar, lParam uintptr) bool {
	if bar == 0 {
		return false
	}
	var rc winRect
	ok, _, _ := procGetWindowRect.Call(bar, uintptr(unsafe.Pointer(&rc)))
	return ok != 0 && ptInRect(rc, int32(int16(lParam)), int32(int16(lParam>>16)))
}

// The popup is owned by the viewer, so it stays above the D3D child without
// becoming topmost over other apps. It accepts mouse clicks but never focus.
func showWinFullscreenBar(owner uintptr) bool {
	instance, _, _ := procGetModuleHandleW.Call(0)
	class := utf16Ptr("XDeskFullscreenToolbar")
	winBarClassOnce.Do(func() {
		cursor, _, _ := procLoadCursorW.Call(0, 32512)
		wc := wndClassExW{
			Size: uint32(unsafe.Sizeof(wndClassExW{})), WndProc: syscall.NewCallback(winFullscreenBarProc),
			Instance: instance, ClassName: class, Cursor: cursor,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
	hwnd, _, _ := procCreateWindowExW.Call(wsExLayered|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(class)), 0, wsPopup, 0, 0, 0, 0, owner, 0, instance, 0)
	if hwnd == 0 {
		return false
	}
	if ok, _, _ := procSetLayeredWindowAttributes.Call(hwnd, 0, 236, lwaAlpha); ok == 0 {
		procDestroyWindow.Call(hwnd)
		return false
	}
	// Request the system's transient backdrop on this popup alone. The dark
	// layered background remains usable if DWM declines or disables acrylic.
	if procDwmSetWindowAttribute.Find() == nil {
		const dwmSystemBackdropType = 38
		transient := int32(3) // DWMSBT_TRANSIENTWINDOW
		procDwmSetWindowAttribute.Call(hwnd, dwmSystemBackdropType, uintptr(unsafe.Pointer(&transient)), unsafe.Sizeof(transient))
	}
	winUI.mu.Lock()
	winUI.fsBarHwnd = hwnd
	winUI.mu.Unlock()
	if !positionWinFullscreenBar() {
		hideWinFullscreenBar()
		return false
	}
	procUpdateWindow.Call(hwnd)
	positionWinMetricsHUD()
	return true
}

func positionWinFullscreenBar() bool {
	winUI.mu.Lock()
	bar, video := winUI.fsBarHwnd, winUI.videoHwnd
	winUI.mu.Unlock()
	if bar == 0 || video == 0 {
		return false
	}
	var rc winRect
	if ok, _, _ := procGetWindowRect.Call(video, uintptr(unsafe.Pointer(&rc))); ok == 0 || rc.Right <= rc.Left {
		return false
	}
	height := winToolbarLayout(true, true, winDPI(video)).barHeight
	// SWP_NOZORDER | SWP_NOACTIVATE | SWP_SHOWWINDOW
	ok, _, _ := procSetWindowPos.Call(bar, 0, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right-rc.Left), uintptr(height), 0x0004|0x0010|0x0040)
	if ok != 0 {
		procInvalidateRect.Call(bar, 0, 0)
	}
	return ok != 0
}

func hideWinFullscreenBar() {
	winUI.mu.Lock()
	bar := winUI.fsBarHwnd
	winUI.fsBarHwnd = 0
	winUI.mu.Unlock()
	if bar != 0 {
		resetWinToolbarInput()
		procDestroyWindow.Call(bar)
		positionWinMetricsHUD()
	}
}

// Tooltip tools are subclassed to a particular HWND. Never reuse them when
// switching between the windowed caption and the full-screen popup.
func resetWinToolbarInput() {
	if draggingDisplay != nil {
		draggingDisplay = nil
		procReleaseCapture.Call()
	}
	winUI.mu.Lock()
	winUI.hoverBarID, winUI.trackingBar = barHitNone, false
	winUI.barItems = nil
	winUI.mu.Unlock()
	if displayTips.hwnd != 0 {
		procDestroyWindow.Call(displayTips.hwnd)
		displayTips.hwnd = 0
		displayTips.tools = nil
		displayTips.strings = nil
	}
}

func winFullscreenBarProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if handleMotionEvent(hwnd, uintptr(msg), wParam) {
		return 0
	}
	switch msg {
	case 0x0021: // WM_MOUSEACTIVATE
		return 3 // MA_NOACTIVATE
	case wmMouseWheel, wmMouseHWheel, wmRButtonDown, wmMButtonDown, wmMButtonUp, wmXButtonDown, wmXButtonUp:
		return 1
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		paintWinToolbar(hwnd)
		return 0
	case wmSetCursor, wmMouseMove, wmMouseLeave, wmRButtonUp, wmLButtonDown, wmLButtonUp, wmCaptureChanged:
		winUI.mu.Lock()
		owner := winUI.hwnd
		winUI.mu.Unlock()
		return winBarMouseEvent(hwnd, owner, msg, wParam, lParam)
	case wmDestroy:
		winUI.mu.Lock()
		if winUI.fsBarHwnd == hwnd {
			winUI.fsBarHwnd = 0
		}
		winUI.mu.Unlock()
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}
