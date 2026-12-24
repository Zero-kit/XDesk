//go:build windows

package viewer

import "unsafe"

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
		if txt := readWinClipboardText(); txt != "" {
			s.SendClipboard(txt)
		} else if pngBytes := readWinClipboardPNG(); len(pngBytes) > 0 {
			go s.SendClipboardImage(pngBytes)
		}
	case cmdToggleLock:
		winUI.mu.Lock()
		locked := winUI.cursorLocked
		winUI.mu.Unlock()
		changeWinMouseMode(hwnd, s, !locked)
	case cmdFullscreen:
		toggleWinFullscreen(hwnd)
	case cmdCAD:
		s.SendShortcut("Ctrl+Alt+Del")
	case cmdCSE:
		s.SendShortcut("Ctrl+Shift+Esc")
	case cmdWinD:
		s.SendShortcut("Win+D")
	case cmdAltTab:
		s.SendShortcut("Alt+Tab")
	case cmdMacSpotlight:
		s.SendShortcut("Cmd+Space")
	case cmdMacCmdTab:
		s.SendShortcut("Cmd+Tab")
	case cmdMacForceQuit:
		s.SendShortcut("Cmd+Option+Esc")
	case cmdMacLock:
		s.SendShortcut("Ctrl+Cmd+Q")
	case cmdToolFiles:
		go s.openTool("files")
	case cmdToolTerminal:
		go s.openTool("terminal")
	case cmdToolWorkspace:
		go s.openTool("workspace")
	case cmdLinuxTerm:
		s.SendShortcut("Ctrl+Alt+T")
	case cmdViewOnly:
		s.SetViewOnly(!s.ViewOnly())
		if s.ViewOnly() {
			winUI.mu.Lock()
			video := winUI.videoHwnd
			winUI.mu.Unlock()
			applyWinCursorLock(video, false)
		}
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
		winUI.mu.Lock()
		next := !winUI.chroma444
		winUI.chroma444 = next
		winUI.mu.Unlock()
		s.changeNativeChroma444(next)
	case cmdCaptureSysKeys:
		winUI.mu.Lock()
		winUI.captureSysKeys = !winUI.captureSysKeys
		winUI.mu.Unlock()
		refreshWinTitleAndBar()
	case cmdPrivacyBlackout:
		winUI.mu.Lock()
		next := !winUI.privacyBlackout
		winUI.mu.Unlock()
		if s.SetPrivacyBlackout(next) {
			winUI.mu.Lock()
			winUI.privacyBlackout = next
			winUI.mu.Unlock()
		}
	case cmdCmdCtrlSwap:
		winUI.mu.Lock()
		next := !winUI.cmdCtrlSwap
		winUI.cmdCtrlSwap = next
		winUI.mu.Unlock()
		s.SetCmdCtrlSwap(next)
	case cmdScreenshot:
		winUI.mu.Lock()
		vhwnd := winUI.videoHwnd
		winUI.mu.Unlock()
		go func() {
			name, err := captureWinScreenshot(vhwnd)
			if err != nil {
				s.notifyTransientStatus(Localized("截图失败: ", "Screenshot failed: ")+err.Error(), 3000000000)
			} else {
				s.notifyTransientStatus(Localized("已截图并复制: ", "Screenshot copied: ")+name, 3000000000)
			}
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
	var pt winPoint
	if video == 0 {
		return
	}
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return
	}
	x, y := uint32(pt.X), uint32(pt.Y)
	var hovered uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		// The 64-bit Win32 ABI passes the two fields of POINT in one register.
		hovered, _, _ = procWindowFromPoint.Call(uintptr(uint64(y)<<32 | uint64(x)))
	} else {
		hovered, _, _ = procWindowFromPoint.Call(uintptr(x), uintptr(y))
	}
	if hovered == video {
		applyWinVideoCursor()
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
	mainHwnd := winUI.hwnd
	locked := winUI.cursorLocked
	capturing := winUI.capturing
	fs := winUI.fullscreen
	fsShowBar := winUI.fsShowBar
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
		if capturing {
			// Win32 suppresses WM_SETCURSOR while SetCapture is active during drags.
			applyWinVideoCursor()
		}
		if fs && !locked && mainHwnd != 0 {
			my := int32(int16((lParam >> 16) & 0xffff))
			if my <= 4 && !fsShowBar {
				winUI.mu.Lock()
				winUI.fsShowBar = true
				winUI.mu.Unlock()
				layoutWinChildren(mainHwnd)
				refreshWinTitleAndBar()
			} else if fsShowBar && my > 12 {
				winUI.mu.Lock()
				winUI.fsShowBar = false
				winUI.mu.Unlock()
				layoutWinChildren(mainHwnd)
			}
		}
		if !locked && s != nil {
			nx, ny := normalizedWinMouse(hwnd, lParam)
			s.SendMouseAbs(nx, ny)
		}
		return 0
	case wmLButtonDown, wmLButtonUp, wmRButtonDown, wmRButtonUp, wmMButtonDown, wmMButtonUp, wmXButtonDown, wmXButtonUp:
		if mainHwnd != 0 && (msg == wmLButtonDown || msg == wmRButtonDown || msg == wmMButtonDown) {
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
			if down {
				winUI.mu.Lock()
				winUI.capturing = true
				winUI.mu.Unlock()
				procSetCapture.Call(hwnd)
				applyWinVideoCursor()
			} else {
				winUI.mu.Lock()
				winUI.capturing = false
				winUI.mu.Unlock()
				procReleaseCapture.Call()
			}
			if locked {
				s.SendMouseButtonRel(btn, down)
			} else {
				nx, ny := normalizedWinMouse(hwnd, lParam)
				s.SendMouseButton(btn, down, nx, ny)
			}
		}
		return 0
	case wmCaptureChanged:
		winUI.mu.Lock()
		stolen := winUI.capturing && lParam != hwnd
		winUI.capturing = false
		winUI.mu.Unlock()
		if stolen && !locked && s != nil {
			go s.ResetInput()
		}
		return 0
	case wmDropFiles:
		handleWinDropFiles(wParam, s)
		return 0
	case wmMouseWheel:
		if s != nil {
			delta := int(int16((wParam >> 16) & 0xffff))
			if delta != 0 {
				s.SendMouseWheel(delta)
			}
		}
		return 0
	case wmMouseHWheel:
		if s != nil {
			delta := int(int16((wParam >> 16) & 0xffff))
			if delta != 0 {
				s.SendMouseWheelXY(delta, 0)
			}
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

// Accessed on the window thread only.
var displayKeyDown, captureKeyDown, viewKeyDown bool
var draggingDisplay *DisplayTab
var displayDragOrigin winPoint

func winViewerWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if handleMotionEvent(hwnd, uintptr(msg), wParam) {
		return 0
	}
	winUI.mu.Lock()
	s := winUI.sess
	locked := winUI.cursorLocked
	clipOn := winUI.clipEnabled
	hoverID := winUI.hoverBarID
	tracking := winUI.trackingBar
	fullScreen := winUI.fullscreen
	winUI.mu.Unlock()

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
	case wmAppThemeChanged, 0x001A, 0x031A: // WM_SETTINGCHANGE, WM_THEMECHANGED
		enableWinDarkTitleBar(hwnd)
		refreshWinTitleAndBar()
		updateWinMetricsHUD()
	case wmAppUpdateUI:
		refreshWinTitleAndBar()
		updateWinMetricsHUD()
		return 0
	case wmAppCursorLock:
		applyWinCursorLock(hwnd, wParam != 0)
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
			dpi := winDPI(hwnd)
			mmi.PtMinTrackSize.X = scaleDPI(760, dpi)
			mmi.PtMinTrackSize.Y = scaleDPI(460, dpi)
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
			barH := winToolbarHeight(hwnd, false)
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
		layoutWinChildren(hwnd)
		positionWinStreamHint()
		if s != nil {
			s.hidden.Store(wParam == 1) // SIZE_MINIMIZED = 1
			go s.sendVisibility()
		}
		return 0
	case 0x0003: // WM_MOVE
		positionWinStreamHint()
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
			if winTearOffReady(hwnd, fullScreen, mx, my) {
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
		showWinDisplayContext(hwnd, int32(int16(lParam&0xffff)), int32(int16((lParam>>16)&0xffff)))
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
		handleWinBarClick(hwnd, mx, my)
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
		if winTearOffReady(hwnd, fullScreen, mx, my) && s != nil {
			go s.detachWinDisplay(hwnd, tab.ID)
		} else if s != nil && !tab.Active {
			selectNativeDisplay(s, tab.ID)
		}
		return 0
	case wmCaptureChanged:
		draggingDisplay = nil
		return 0
	case wmKillFocus:
		applyWinCursorLock(hwnd, false)
		if s != nil {
			go s.ResetInput()
		}
	case wmActivate:
		if (wParam&0xffff) != 0 && clipOn && s != nil {
			if txt := readWinClipboardText(); txt != "" {
				winUI.mu.Lock()
				changed := txt != winUI.lastClipText
				if changed {
					winUI.lastClipText = txt
				}
				winUI.mu.Unlock()
				if changed {
					s.SendClipboard(txt)
				}
			}
		}
	case wmInput:
		if locked && s != nil {
			var raw rawInputMouse
			sz := uint32(unsafe.Sizeof(raw))
			ret, _, _ := procGetRawInputData.Call(lParam, 0x10000003, uintptr(unsafe.Pointer(&raw)), uintptr(unsafe.Pointer(&sz)), unsafe.Sizeof(raw.Header))
			if int32(ret) > 0 && raw.Header.Type == 0 && (raw.Mouse.Flags&0x01) == 0 {
				if raw.Mouse.LastX != 0 || raw.Mouse.LastY != 0 {
					s.SendMouseRel(int(raw.Mouse.LastX), int(raw.Mouse.LastY))
				}
			}
		}
		return 0
	case wmMouseWheel:
		if s != nil {
			delta := int(int16((wParam >> 16) & 0xffff))
			if delta != 0 {
				s.SendMouseWheel(delta)
			}
		}
		return 0
	case wmMouseHWheel:
		if s != nil {
			delta := int(int16((wParam >> 16) & 0xffff))
			if delta != 0 {
				s.SendMouseWheelXY(delta, 0)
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
		if vk == 0x44 {
			if !isRepeat {
				displayKeyDown = keyDown(0x11) && keyDown(0x12) && cycleWinDisplay(s)
			}
			if displayKeyDown {
				return 0
			}
		}
		if vk == 0x4B {
			if !isRepeat {
				captureKeyDown = keyDown(0x11) && keyDown(0x12)
				if captureKeyDown {
					handleWinCommand(hwnd, cmdCaptureSysKeys)
				}
			}
			if captureKeyDown {
				return 0
			}
		}
		if vk == 0x56 {
			if !isRepeat {
				viewKeyDown = keyDown(0x11) && keyDown(0x12)
				if viewKeyDown {
					handleWinCommand(hwnd, cmdViewOnly)
				}
			}
			if viewKeyDown {
				return 0
			}
		}
		if !isRepeat {
			if vk == 0x7A || (vk == 0x46 && keyDown(0x11) && keyDown(0x12)) { // F11 or Ctrl+Alt+F
				toggleWinFullscreen(hwnd)
				return 0
			}
			if vk == 0x4C && keyDown(0x11) && keyDown(0x12) { // Ctrl+Alt+L
				changeWinMouseMode(hwnd, s, !locked)
				return 0
			}
			if vk == 0x49 && keyDown(0x11) && keyDown(0x10) { // Ctrl+Shift+I
				handleWinCommand(hwnd, cmdMetricsHUD)
				return 0
			}
			if vk == 0x56 && keyDown(0x11) && clipOn && s != nil { // Ctrl+V
				if txt := readWinClipboardText(); txt != "" {
					s.SendClipboard(txt)
				} else if pngBytes := readWinClipboardPNG(); len(pngBytes) > 0 {
					go s.SendClipboardImage(pngBytes)
				}
			}
		}
		isMod := vk == 0x10 || vk == 0x11 || vk == 0x12 || vk == 0x5B || vk == 0x5C
		if s != nil && vk > 0 && vk != 0xE5 && (!isRepeat || !isMod) {
			s.SendKey(vk, true)
		}
		return 0
	case wmKeyUp, wmSysKeyUp:
		vk := uint16(wParam & 0xffff)
		if vk == 0x56 && viewKeyDown {
			viewKeyDown = false
			return 0
		}
		if vk == 0x4B && captureKeyDown {
			captureKeyDown = false
			return 0
		}
		if vk == 0x44 && displayKeyDown {
			displayKeyDown = false
			return 0
		}
		if vk == 0xE5 {
			scan := (lParam >> 16) & 0xFF
			if mapped, _, _ := procMapVirtualKeyW.Call(scan, 3); mapped != 0 {
				vk = uint16(mapped)
			}
		}
		if s != nil && vk > 0 && vk != 0xE5 {
			s.SendKey(vk, false)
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

func winTearOffReady(hwnd uintptr, fullscreen bool, x, y int32) bool {
	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	rc.Bottom = winToolbarHeight(hwnd, fullscreen)
	dx, dy := int64(x-displayDragOrigin.X), int64(y-displayDragOrigin.Y)
	threshold := int64(scaleDPI(48, winDPI(hwnd)))
	return !ptInRect(rc, x, y) && dx*dx+dy*dy >= threshold*threshold
}
