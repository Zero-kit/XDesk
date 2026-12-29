//go:build windows

package viewer

import (
	"time"
	"unsafe"
)

func syncWinClipboardText(s *Session, text string) {
	active := s.routed()
	current := active.attempt.Load()
	winUI.mu.Lock()
	synced := current != nil && current == winUI.lastClipAttempt && text == winUI.lastClipText
	winUI.mu.Unlock()
	if synced || !active.SendClipboard(text) {
		return
	}
	winUI.mu.Lock()
	winUI.lastClipText = text
	winUI.lastClipAttempt = current
	winUI.mu.Unlock()
}

func syncWinClipboard(s *Session) {
	sent := false
	if s.routed().effectiveClipboard() == clipOff {
		return
	}
	if txt := readWinClipboardText(); txt != "" {
		sent = s.SendClipboard(txt)
	} else if s.routed().clipboardImages() {
		sent = s.SendClipboardImage(readWinClipboardPNG())
	}
	if sent {
		s.notifyTransientStatus(Localized("剪贴板已发送", "Clipboard sent"), 2*time.Second)
	} else {
		s.notifyTransientStatus(Localized("未能发送剪贴板，请检查内容或连接", "Clipboard not sent. Check the content or connection."), 3*time.Second)
	}
}

func handleWinCommand(hwnd uintptr, id uintptr) {
	winUI.mu.Lock()
	s := winUI.sess
	winUI.mu.Unlock()
	if s == nil {
		return
	}
	switch id {
	case cmdQualEco:
		s.changeNativeStreamPrefs("eco", 0)
	case cmdQualBalanced:
		s.changeNativeStreamPrefs("balanced", 0)
	case cmdQualOriginal:
		s.changeNativeStreamPrefs("original", 0)
	case cmdFPS30:
		s.changeNativeStreamPrefs("", 30)
	case cmdFPS60:
		s.changeNativeStreamPrefs("", 60)
	case cmdFPS120:
		s.changeNativeStreamPrefs("", 120)
	case cmdFPS144:
		s.changeNativeStreamPrefs("", 144)
	case cmdTransAuto:
		winUI.mu.Lock()
		winUI.transport = "auto"
		winUI.mu.Unlock()
		refreshWinTitleAndBar()
		go s.SetTransportMode("auto")
	case cmdTransTurn:
		winUI.mu.Lock()
		winUI.transport = "turn"
		winUI.mu.Unlock()
		refreshWinTitleAndBar()
		go s.SetTransportMode("turn")
	case cmdTransWS:
		winUI.mu.Lock()
		winUI.transport = "ws-relay"
		winUI.mu.Unlock()
		refreshWinTitleAndBar()
		go s.SetTransportMode("ws-relay")
	case cmdNextDisplay:
		cycleWinDisplay(s)
	case cmdToggleAudio:
		winUI.mu.Lock()
		next := !winUI.audioOn
		winUI.audioOn = next
		winUI.mu.Unlock()
		s.SetAudio(next)
		refreshWinTitleAndBar()
	case cmdSyncClip:
		if s.routed().effectiveClipboard() == clipOff {
			return
		}
		go syncWinClipboard(s)
	case cmdAutoMouse:
		changeWinMouseMode(hwnd, s, "auto")
	case cmdToggleLock:
		winUI.mu.Lock()
		locked := winUI.cursorLocked
		winUI.mu.Unlock()
		if locked {
			changeWinMouseMode(hwnd, s, "absolute")
		} else {
			changeWinMouseMode(hwnd, s, "relative")
		}
	case cmdFullscreen:
		toggleWinFullscreen(hwnd)
	case cmdToolFiles:
		go s.openTool("files")
	case cmdToolTerminal:
		go s.openTool("terminal")
	case cmdToolWorkspace:
		go s.openTool("workspace")
	case cmdViewOnly:
		s.SetViewOnly(!s.ViewOnly())
		syncWinMouseMode(hwnd)
		refreshWinVideoCursor()
		refreshWinTitleAndBar()
	case cmdLocalCursor, cmdRemoteCursor, cmdHiddenCursor:
		if s.ViewOnly() {
			return
		}
		winUI.mu.Lock()
		winUI.remoteCursor = id == cmdRemoteCursor
		winUI.hiddenCursor = id == cmdHiddenCursor
		winUI.mu.Unlock()
		s.SetRemoteCursor(id == cmdRemoteCursor)
		refreshWinVideoCursor()
	case cmdChroma444:
		s.changeNativeChroma444(!s.routed().chroma444.Load())
	case cmdCaptureSysKeys:
		winUI.mu.Lock()
		winUI.captureSysKeys = winUI.keyboardHookReady && !winUI.captureSysKeys
		winUI.mu.Unlock()
		refreshWinTitleAndBar()
	case cmdPrivacyBlackout:
		s.SetPrivacyBlackout(!s.routed().privacyMode.Load())
	case cmdCmdCtrlSwap:
		s.SetCmdCtrlSwap(!s.routed().cmdCtrlSwap.Load())
	case cmdScreenshot:
		winUI.mu.Lock()
		renderer := winUI.renderer
		winUI.mu.Unlock()
		go func() {
			s.reportScreenshot(captureWinScreenshot(renderer))
		}()
	case cmdMetricsHUD:
		mh := ensureWinMetricsHUD(hwnd)
		winUI.mu.Lock()
		winUI.showMetrics = !winUI.showMetrics
		show := winUI.showMetrics
		winUI.mu.Unlock()
		if show {
			fadeWinPanel(mh, 232)
			updateWinMetricsHUD()
		} else {
			positionWinMetricsHUD()
		}
	case cmdPowerLock:
		go s.SendPowerAction("lock")
	case cmdPowerSleep:
		go s.SendPowerAction("sleep")
	case cmdPowerRestart:
		if showShadcnWinConfirm(hwnd, Localized("确认重启远端设备？", "Restart remote device?"), Localized("该操作会立即在远端主机生效，未保存的工作可能会丢失。", "This takes effect immediately. Unsaved work on the remote device may be lost."), Localized("立即重启", "Restart now")) {
			go s.SendPowerAction("restart")
		}
	case cmdPowerShutdown:
		if showShadcnWinConfirm(hwnd, Localized("确认关机远端设备？", "Shut down remote device?"), Localized("该操作会立即在远端主机生效，未保存的工作可能会丢失。", "This takes effect immediately. Unsaved work on the remote device may be lost."), Localized("立即关机", "Shut down now")) {
			go s.SendPowerAction("shutdown")
		}
	case cmdRefreshStream:
		go s.RefreshStream()
	case cmdDisconnect:
		saveWinViewerGeometry(hwnd)
		procDestroyWindow.Call(hwnd)
	}
}

// A refresh can arrive while the pointer is stationary over a local popup.
func refreshWinVideoCursor() {
	winUI.mu.Lock()
	video := winUI.videoHwnd
	winUI.mu.Unlock()
	if winCursorOverVideo(video) {
		applyWinVideoCursor()
	}
}

func winCursorOverVideo(video uintptr) bool {
	var pt winPoint
	ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return video != 0 && ok != 0 && winWindowAtPoint(pt) == video
}

func winWindowAtPoint(pt winPoint) uintptr {
	x, y := uint32(pt.X), uint32(pt.Y)
	var hovered uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		// The 64-bit Win32 ABI passes the two fields of POINT in one register.
		hovered, _, _ = procWindowFromPoint.Call(uintptr(uint64(y)<<32 | uint64(x)))
	} else {
		hovered, _, _ = procWindowFromPoint.Call(uintptr(x), uintptr(y))
	}
	return hovered
}

// Only the window thread reads this. SetCursorPos queues a WM_MOUSEMOVE,
// which must not go back to the host or activate the full-screen toolbar.
var winAlignedCursor *winPoint

func alignWinCursor(hwnd uintptr, s *Session, x, y int) {
	winUI.mu.Lock()
	video := winUI.videoHwnd
	winUI.mu.Unlock()
	if !winMouseFocused(hwnd, s) || !winCursorOverVideo(video) {
		return
	}
	vx, vy, w, h, ready := winVideoViewport(video)
	dx, dy, ok := cursorPoint(x, y, w, h)
	if !ready || !ok {
		return
	}
	local := winPoint{int32(vx + dx), int32(vy + dy)}
	screen := local
	if ok, _, _ := procClientToScreen.Call(video, uintptr(unsafe.Pointer(&screen))); ok == 0 || winWindowAtPoint(screen) != video {
		return
	}
	if ok, _, _ := procSetCursorPos.Call(uintptr(screen.X), uintptr(screen.Y)); ok != 0 {
		winAlignedCursor = &local
	}
}

func applyWinVideoCursor() {
	winUI.mu.Lock()
	locked := winUI.cursorLocked
	remoteCur := winUI.remoteCursor || winUI.hiddenCursor || (winUI.sess != nil && winUI.sess.ViewOnly())
	shape := winUI.cursorShape
	customCur := winUI.customCursor
	winUI.mu.Unlock()
	if locked || remoteCur {
		procSetCursor.Call(0)
	} else if customCur != 0 {
		procSetCursor.Call(customCur)
	} else {
		cur, _, _ := procLoadCursorW.Call(0, cursorIDForShape(shape))
		procSetCursor.Call(cur)
	}
}

func winVideoWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	winUI.mu.Lock()
	s := winUI.sess
	keys := winUI.keyQueue
	mainHwnd := winUI.hwnd
	locked := winUI.cursorLocked
	autoLock := winUI.remoteWantsLock && winUI.mouseMode != "relative" && winUI.mouseMode != "absolute"
	held := winUI.videoButtons
	capturing := held != 0
	fs := winUI.fullscreen
	bar := winUI.fsBarHwnd
	winUI.mu.Unlock()

	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmSetCursor:
		if (lParam & 0xffff) == 1 { // HTCLIENT
			applyWinVideoCursor()
			return 1
		}
	case wmMouseMove:
		if winAlignedCursor != nil {
			if winAlignedCursor.X == int32(int16(lParam)) && winAlignedCursor.Y == int32(int16(lParam>>16)) {
				return 0
			}
			winAlignedCursor = nil
		}
		if !locked && autoLock && winMouseFocused(mainHwnd, s) {
			syncWinMouseMode(mainHwnd)
			return 0
		}
		if capturing {
			// Win32 suppresses WM_SETCURSOR while SetCapture is active during drags.
			applyWinVideoCursor()
		}
		if fs && !locked && mainHwnd != 0 {
			show, consume := winFullscreenBarMotion(winDPI(hwnd), int32(int16(lParam>>16)), bar != 0, locked, capturing)
			if show && bar == 0 {
				consume = showWinFullscreenBar(mainHwnd)
			} else if !show && bar != 0 {
				hideWinFullscreenBar()
			}
			if consume {
				return 0
			}
		}
		if !locked && winMouseFocused(mainHwnd, s) {
			nx, ny := normalizedWinMouse(hwnd, lParam)
			s.SendMouseAbs(nx, ny)
		}
		return 0
	case wmLButtonDown, wmLButtonUp, wmRButtonDown, wmRButtonUp, wmMButtonDown, wmMButtonUp, wmXButtonDown, wmXButtonUp:
		// Ignore queued video clicks that now fall under the newly shown bar.
		// A captured remote drag must still receive its matching release.
		if bar != 0 && !capturing {
			_, consume := winFullscreenBarMotion(winDPI(hwnd), int32(int16(lParam>>16)), true, locked, false)
			if consume {
				return 0
			}
		}
		if mainHwnd != 0 && (msg == wmLButtonDown || msg == wmRButtonDown || msg == wmMButtonDown || msg == wmXButtonDown) {
			procSetFocus.Call(mainHwnd)
		}
		if s != nil {
			btn := 0
			down := false
			switch msg {
			case wmLButtonDown:
				btn, down = 0, true
			case wmLButtonUp:
				btn, down = 0, false
			case wmRButtonDown:
				btn, down = 2, true
			case wmRButtonUp:
				btn, down = 2, false
			case wmMButtonDown:
				btn, down = 1, true
			case wmMButtonUp:
				btn, down = 1, false
			case wmXButtonDown, wmXButtonUp:
				down = msg == wmXButtonDown
				if ((wParam >> 16) & 0xffff) == 1 {
					btn = 3
				} else {
					btn = 4
				}
			}
			next, forward := held.update(btn, down)
			if !forward {
				return 0
			}
			winUI.mu.Lock()
			winUI.videoButtons = next
			winUI.mu.Unlock()
			if !capturing {
				procSetCapture.Call(hwnd)
				applyWinVideoCursor()
			} else if next == 0 {
				procReleaseCapture.Call()
			}
			if keys != nil {
				fields := map[string]any{"type": "mb", "btn": btn, "dn": down}
				if !locked {
					nx, ny := normalizedWinMouse(hwnd, lParam)
					fields["has_xy"], fields["x"], fields["y"] = true, nx, ny
				}
				keys.enqueueEvent(nativeInputEvent{pointer: func(valid func() bool) { s.sendControlPacketIf(fields, valid) }})
			}
		}
		return 0
	case wmCaptureChanged:
		winUI.mu.Lock()
		stolen := winUI.videoButtons != 0 && lParam != hwnd
		winUI.videoButtons = 0
		winUI.mu.Unlock()
		if stolen && !locked && s != nil {
			if keys != nil {
				keys.invalidate()
			}
			s.resetInputAsync()
		}
		return 0
	case wmDropFiles:
		handleWinDropFiles(wParam, s)
		return 0
	case wmMouseWheel:
		if s != nil && keys != nil && !winBarWheel(bar, lParam) {
			delta := int(int16((wParam >> 16) & 0xffff))
			if delta != 0 {
				keys.enqueueEvent(nativeInputEvent{pointer: func(valid func() bool) { s.sendMouseWheelIf(0, delta, valid) }})
			}
		}
		return 0
	case wmMouseHWheel:
		if s != nil && keys != nil && !winBarWheel(bar, lParam) {
			delta := int(int16((wParam >> 16) & 0xffff))
			if delta != 0 {
				keys.enqueueEvent(nativeInputEvent{pointer: func(valid func() bool) { s.sendMouseWheelIf(delta, 0, valid) }})
			}
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

// Accessed on the window thread only.
var winLocalKeys [256]bool
var draggingDisplay *DisplayTab
var displayDragOrigin winPoint

func winViewerShortcut(vk uint16, ctrl, alt, shift bool) uintptr {
	if vk == 0x7A { // F11
		return cmdFullscreen
	}
	if ctrl && shift && vk == 'I' {
		return cmdMetricsHUD
	}
	if ctrl && alt {
		switch vk {
		case 'D':
			return cmdNextDisplay
		case 'F':
			return cmdFullscreen
		case 'K':
			return cmdCaptureSysKeys
		case 'L':
			if shift {
				return cmdAutoMouse
			}
			return cmdToggleLock
		case 'V':
			return cmdViewOnly
		}
	}
	return 0
}

func winViewerWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if handleMotionEvent(hwnd, uintptr(msg), wParam) {
		return 0
	}
	winUI.mu.Lock()
	s := winUI.sess
	keys := winUI.keyQueue
	locked := winUI.cursorLocked
	clipOn := s != nil && s.routed().effectiveClipboard() != clipOff
	fullScreen := winUI.fullscreen
	bar := winUI.fsBarHwnd
	renderer := winUI.renderer
	winUI.mu.Unlock()

	// The video's child window can keep its dimensions while the main
	// window moves to a different monitor or Windows switches HDR modes.
	if renderer != nil && (msg == wmMove || msg == wmDisplayChange || msg == wmSettingChange) {
		renderer.invalidateOutput()
	}
	switch msg {
	case wmAppHideDisplay:
		hideWinDisplay(s, uint32(wParam), true)
		return 0
	case wmAppDetachedClosed:
		detachedWinDisplayClosed(uint32(wParam))
		return 0
	case wmAppRestoreDisplay:
		restoreWinDisplay(s, uint32(wParam))
		return 0
	case wmAppThemeChanged, wmSettingChange, 0x031A: // WM_THEMECHANGED
		enableWinDarkTitleBar(hwnd)
		refreshWinTitleAndBar()
		updateWinMetricsHUD()
	case wmAppUpdateUI:
		refreshWinTitleAndBar()
		updateWinMetricsHUD()
		return 0
	case wmAppCursorLock:
		winUI.mu.Lock()
		winUI.remoteWantsLock = wParam == winCursorLock
		mode := winUI.mouseMode
		winUI.mu.Unlock()
		if mode != "absolute" && mode != "relative" {
			syncWinMouseMode(hwnd)
			if locked && wParam == winCursorUnlockAlign {
				alignWinCursor(hwnd, s, int(uint16(lParam)), int(uint16(lParam>>16)))
			}
		}
		return 0
	case wmAppRefreshCursor:
		refreshWinVideoCursor()
		return 0
	case wmAppStreamHint:
		showWinStreamHint(hwnd)
		return 0

	case wmCommand:
		handleWinCommand(hwnd, wParam&0xffff)
		return 0
	case wmGetMinMaxInfo:
		if lParam != 0 {
			mmi := (*minMaxInfo)(unsafe.Pointer(lParam))
			mmi.PtMinTrackSize.X, mmi.PtMinTrackSize.Y = winViewerMinimum(winMonitorBounds(hwnd, false), winDPI(hwnd))
			return 0
		}
	case wmDpiChanged:
		if lParam != 0 {
			rc := (*winRect)(unsafe.Pointer(lParam))
			procSetWindowPos.Call(
				hwnd, 0,
				uintptr(rc.Left), uintptr(rc.Top),
				uintptr(rc.Right-rc.Left), uintptr(rc.Bottom-rc.Top),
				0x0004|0x0010, // SWP_NOZORDER | SWP_NOACTIVATE
			)
		}
		layoutWinChildren(hwnd)
		refreshWinTitleAndBar()
		return 0
	case wmNCCalcSize:
		winUI.mu.Lock()
		fs := winUI.fullscreen
		winUI.mu.Unlock()
		if wParam != 0 && !fs {
			rc := (*winRect)(unsafe.Pointer(lParam))
			origTop := rc.Top
			procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
			if isWinMaximized(hwnd) {
				rc.Top = origTop + winResizeBorderY(hwnd)
			} else {
				rc.Top = origTop
			}
			return 0
		}
	case wmNCHitTest:
		winUI.mu.Lock()
		fs := winUI.fullscreen
		winUI.mu.Unlock()
		if !fs {
			pt := winPoint{
				X: int32(int16(lParam & 0xffff)),
				Y: int32(int16((lParam >> 16) & 0xffff)),
			}
			procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			var crc winRect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&crc)))
			cw := crc.Right - crc.Left
			dpi := winDPI(hwnd)
			barH := winToolbarLayout(false, false, dpi).barHeight
			resizeTop := scaleDPI(5, dpi)
			cornerW := scaleDPI(8, dpi)
			if !isWinMaximized(hwnd) && pt.Y >= 0 && pt.Y < resizeTop {
				if pt.X < cornerW {
					return htTopLeft
				}
				if pt.X >= cw-cornerW {
					return htTopRight
				}
				return htTop
			}
			if pt.Y >= 0 && pt.Y < barH {
				if hitTestWinBar(pt.X, pt.Y) != barHitNone {
					return htClient
				}
				return htCaption
			}
		}
	case wmPaint:
		paintWinToolbar(hwnd)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		if wParam == 1 {
			hideWinFullscreenBar()
			applyWinCursorLock(hwnd, false)
		}
		layoutWinChildren(hwnd)
		positionWinStreamHint()
		if s != nil {
			s.SetHidden(wParam == 1) // SIZE_MINIMIZED = 1
		}
		return 0
	case wmMove:
		if bar != 0 && !positionWinFullscreenBar() {
			hideWinFullscreenBar()
		}
		positionWinStreamHint()
		positionWinMetricsHUD()
	case 0x001c: // WM_ACTIVATEAPP
		if wParam == 0 {
			hideWinFullscreenBar()
		}
	case wmSetCursor, wmMouseMove, wmMouseLeave, wmRButtonUp, wmLButtonDown, wmLButtonUp, wmCaptureChanged:
		if !fullScreen {
			return winBarMouseEvent(hwnd, hwnd, msg, wParam, lParam)
		}
	case wmSetFocus:
		if s != nil {
			s.gamepadBlurred.Store(false)
		}
		syncWinMouseMode(hwnd)
	case wmKillFocus:
		winAlignedCursor = nil
		applyWinCursorLock(hwnd, false)
		if s != nil {
			if keys != nil {
				keys.invalidate()
			}
			s.gamepadBlurred.Store(true)
			s.resetInputAsync()
		}
	case wmActivate:
		if (wParam&0xffff) != 0 && clipOn && s != nil {
			if txt := readWinClipboardText(); txt != "" {
				syncWinClipboardText(s, txt)
			}
		}
	case wmInput:
		if locked && wParam == 0 && s != nil {
			var raw rawInputMouse
			sz := uint32(unsafe.Sizeof(raw))
			ret, _, _ := procGetRawInputData.Call(lParam, 0x10000003, uintptr(unsafe.Pointer(&raw)), uintptr(unsafe.Pointer(&sz)), unsafe.Sizeof(raw.Header))
			if ret == unsafe.Sizeof(raw) && raw.Header.Type == 0 && (raw.Mouse.Flags&0x01) == 0 {
				if raw.Mouse.LastX != 0 || raw.Mouse.LastY != 0 {
					s.SendMouseRel(int(raw.Mouse.LastX), int(raw.Mouse.LastY))
				}
			}
		}
		// Foreground WM_INPUT requires DefWindowProc to clean up the handle.
	case wmMouseWheel:
		if s != nil && keys != nil && !winBarWheel(bar, lParam) {
			delta := int(int16((wParam >> 16) & 0xffff))
			if delta != 0 {
				keys.enqueueEvent(nativeInputEvent{pointer: func(valid func() bool) { s.sendMouseWheelIf(0, delta, valid) }})
			}
		}
		return 0
	case wmMouseHWheel:
		if s != nil && keys != nil && !winBarWheel(bar, lParam) {
			delta := int(int16((wParam >> 16) & 0xffff))
			if delta != 0 {
				keys.enqueueEvent(nativeInputEvent{pointer: func(valid func() bool) { s.sendMouseWheelIf(delta, 0, valid) }})
			}
		}
		return 0
	case wmKeyDown, wmSysKeyDown:
		vk := uint16(wParam & 0xffff)
		if vk == 0xE5 { // VK_PROCESSKEY fallback if an IME still intercepts
			scan := (lParam >> 16) & 0xFF
			if mapped, _, _ := procMapVirtualKeyW.Call(scan, 3); mapped != 0 {
				vk = uint16(mapped)
			}
		}
		isRepeat := (lParam & (1 << 30)) != 0
		// Repeat and release belong to the original key-down, even after a
		// modifier was released or the shortcut changed the input policy.
		if vk < 256 {
			if !isRepeat {
				cmd := winViewerShortcut(vk, keyDown(0x11), keyDown(0x12), keyDown(0x10))
				winLocalKeys[vk] = cmd != 0
				if cmd == cmdNextDisplay {
					winLocalKeys[vk] = cycleWinDisplay(s)
				} else if cmd != 0 {
					handleWinCommand(hwnd, cmd)
				}
			}
			if winLocalKeys[vk] {
				return 0
			}
		}
		if !isRepeat {
			if vk == 0x56 && keyDown(0x11) && clipOn && s != nil { // Ctrl+V
				if txt := readWinClipboardText(); txt != "" {
					syncWinClipboardText(s, txt)
				} else if s.routed().clipboardImages() {
					go func() {
						if s.routed().clipboardImages() {
							s.SendClipboardImage(readWinClipboardPNG())
						}
					}()
				}
			}
		}
		isMod := vk == 0x10 || vk == 0x11 || vk == 0x12 || vk == 0x5B || vk == 0x5C
		if keys != nil && vk > 0 && vk != 0xE5 && (!isRepeat || !isMod) {
			keys.enqueue(vk, true)
		}
		return 0
	case wmKeyUp, wmSysKeyUp:
		vk := uint16(wParam & 0xffff)
		if vk < 256 && winLocalKeys[vk] {
			winLocalKeys[vk] = false
			return 0
		}
		if vk == 0xE5 {
			scan := (lParam >> 16) & 0xFF
			if mapped, _, _ := procMapVirtualKeyW.Call(scan, 3); mapped != 0 {
				vk = uint16(mapped)
			}
		}
		if keys != nil && vk > 0 && vk != 0xE5 {
			keys.enqueue(vk, false)
		}
		return 0
	case wmDropFiles:
		handleWinDropFiles(wParam, s)
		return 0
	case wmClose:
		saveWinViewerGeometry(hwnd)
		applyWinCursorLock(hwnd, false)
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		displayTips.hwnd = 0
		displayTips.tools = nil
		displayTips.strings = nil
		applyWinCursorLock(hwnd, false)
		winUI.mu.Lock()
		winUI.customCursor = 0
		mh := winUI.metricsHwnd
		winUI.metricsHwnd = 0
		winUI.mu.Unlock()
		clearWinCursorCache()
		if mh != 0 {
			procDestroyWindow.Call(mh)
		}
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

// The popup and the main client share their origin in full screen. Track
// pointer capture on the painted surface, but run commands on the owner.
func winBarMouseEvent(hwnd, owner uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	winUI.mu.Lock()
	s := winUI.sess
	hoverID := winUI.hoverBarID
	tracking := winUI.trackingBar
	winUI.mu.Unlock()
	switch msg {
	case wmSetCursor:
		if (lParam & 0xffff) == 1 { // HTCLIENT (toolbar area)
			curID := uintptr(32512) // IDC_ARROW
			if hoverID != barHitNone && hoverID != barHitWinMin && hoverID != barHitWinMax && hoverID != barHitWinClose {
				curID = 32649 // IDC_HAND
			}
			cur, _, _ := procLoadCursorW.Call(0, curID)
			procSetCursor.Call(cur)
			return 1
		}
	case wmMouseMove:
		mx := int32(int16(lParam & 0xffff))
		my := int32(int16((lParam >> 16) & 0xffff))
		if draggingDisplay != nil {
			cursor := uintptr(32649) // IDC_HAND
			if winTearOffReady(hwnd, mx, my) {
				cursor = 32646
			} // IDC_SIZEALL
			h, _, _ := procLoadCursorW.Call(0, cursor)
			procSetCursor.Call(h)
			return 0
		}
		nextHover := hitTestWinBar(mx, my)
		if !tracking {
			tme := trackMouseEventStruct{
				CbSize:    uint32(unsafe.Sizeof(trackMouseEventStruct{})),
				DwFlags:   0x00000002, // TME_LEAVE
				HwndTrack: hwnd,
			}
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			winUI.mu.Lock()
			winUI.trackingBar = true
			winUI.mu.Unlock()
		}
		if nextHover != hoverID {
			winUI.mu.Lock()
			winUI.hoverBarID = nextHover
			winUI.mu.Unlock()
			refreshWinTitleAndBar()
		}
		return 0
	case wmMouseLeave:
		winUI.mu.Lock()
		changed := winUI.hoverBarID != barHitNone
		winUI.hoverBarID = barHitNone
		winUI.trackingBar = false
		winUI.mu.Unlock()
		if changed {
			refreshWinTitleAndBar()
		}
		return 0
	case wmRButtonUp:
		showWinDisplayContext(owner, int32(int16(lParam&0xffff)), int32(int16((lParam>>16)&0xffff)))
		return 0
	case wmLButtonDown:
		mx := int32(int16(lParam & 0xffff))
		my := int32(int16((lParam >> 16) & 0xffff))
		winUI.mu.Lock()
		for _, item := range winUI.barItems {
			if item.display != nil && !item.remove && ptInRect(item.rect, mx, my) {
				tab := *item.display
				draggingDisplay = &tab
				displayDragOrigin = winPoint{mx, my}
				break
			}
		}
		winUI.mu.Unlock()
		if draggingDisplay != nil {
			procSetCapture.Call(hwnd)
			return 0
		}
		handleWinBarClick(owner, hwnd, mx, my)
		return 0
	case wmLButtonUp:
		if draggingDisplay == nil {
			return 0
		}
		tab := *draggingDisplay
		draggingDisplay = nil
		procReleaseCapture.Call()
		mx := int32(int16(lParam & 0xffff))
		my := int32(int16((lParam >> 16) & 0xffff))
		if winTearOffReady(hwnd, mx, my) && s != nil {
			go s.detachWinDisplay(owner, tab.ID)
		} else if s != nil && !tab.Active {
			selectNativeDisplay(s, tab.ID)
		}
		return 0
	case wmCaptureChanged:
		draggingDisplay = nil
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func winTearOffReady(hwnd uintptr, x, y int32) bool {
	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	rc.Bottom = winToolbarLayout(false, false, winDPI(hwnd)).barHeight
	dx, dy := int64(x-displayDragOrigin.X), int64(y-displayDragOrigin.Y)
	threshold := int64(scaleDPI(48, winDPI(hwnd)))
	return !ptInRect(rc, x, y) && dx*dx+dy*dy >= threshold*threshold
}
