//go:build windows

package viewer

import (
	"sync"
	"syscall"
	"unsafe"
)

type winMenuItem struct {
	Label     string
	Hint      string
	Cmd       uintptr
	Checked   bool
	Danger    bool
	Separator bool
	Header    bool
}

const (
	wsExTopmost  = 0x00000008
	wsExToolWin  = 0x00000080
	csDropShadow = 0x00020000
)

type winActionAccess struct{ viewOnly, clipboard, fixedShare, keyboardHook, rawMouse bool }

// Hide actions which cannot be executed. View-only still supports display
// switching and local viewing tools, including screenshots and metrics.
func availableWinActions(items []winMenuItem, access winActionAccess) []winMenuItem {
	out := items[:0]
	for _, item := range items {
		if !access.keyboardHook && item.Cmd == cmdCaptureSysKeys || !access.rawMouse && (item.Cmd == cmdAutoMouse || item.Cmd == cmdToggleLock) {
			continue
		}
		if access.fixedShare && (item.Cmd == cmdViewOnly || item.Cmd == cmdChroma444) {
			continue
		}
		if access.viewOnly {
			switch item.Cmd {
			case cmdViewOnly, cmdNextDisplay, cmdChroma444, cmdMetricsHUD, cmdRefreshStream, cmdScreenshot:
			default:
				continue
			}
		} else if item.Cmd == cmdSyncClip && !access.clipboard {
			continue
		}
		out = append(out, item)
	}
	return out
}

type winShadcnMenuState struct {
	mu                          sync.Mutex
	hwnd                        uintptr
	parent                      uintptr
	items                       []winMenuItem
	rects                       []winRect
	hoverIdx                    int
	offset, maxOffset, viewport int32
	selected                    uintptr
	done                        bool
	dwmBorder                   bool
}

type winMonitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

var (
	winMenuClassOnce sync.Once
	winMenuState     winShadcnMenuState
)

func registerWinShadcnMenuClass() {
	winMenuClassOnce.Do(func() {
		inst, _, _ := procGetModuleHandleW.Call(0)
		clsName := utf16Ptr("XDeskShadcnMenu")
		curArrow, _, _ := procLoadCursorW.Call(0, 32512)
		wc := wndClassExW{
			Size:      uint32(unsafe.Sizeof(wndClassExW{})),
			Style:     csDropShadow,
			WndProc:   syscall.NewCallback(winShadcnMenuProc),
			Instance:  inst,
			Cursor:    curArrow,
			ClassName: clsName,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
}

func paintWinShadcnMenu(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0 || h <= 0 {
		return
	}

	dpi := winDPI(hwnd)
	sc := func(v int32) int32 { return scaleDPI(v, dpi) }

	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	oldBmp, _, _ := procSelectObject.Call(memDC, bmp)
	defer func() {
		procSelectObject.Call(memDC, oldBmp)
		procDeleteObject.Call(bmp)
		procDeleteDC.Call(memDC)
	}()

	pal := curWinPalette()
	cBg := pal.MenuBg
	cBorder := pal.MenuBorder
	cHover := pal.MenuHover
	cText := pal.TextMain
	cMuted := pal.TextMuted
	cDanger := pal.MenuDangerFg
	cDangerBg := pal.MenuDangerBg

	if !beginWinChrome(memDC, rc, cBg) {
		fillWinChromeRect(memDC, rc, cBg)
	}
	winMenuState.mu.Lock()
	nativeBorder := winMenuState.dwmBorder
	winMenuState.mu.Unlock()
	if !nativeBorder {
		drawWinRoundBox(memDC, rc, sc(4), cBg, cBorder, true)
	}

	procSetBkMode.Call(memDC, 1) // TRANSPARENT
	fontReg := makeWinFont(sc(12), 400, "Microsoft YaHei UI")
	fontHdr := makeWinFont(sc(12), 700, "Microsoft YaHei UI")
	fontHint := makeWinFont(sc(12), 400, "Consolas")
	defer func() {
		procDeleteObject.Call(fontReg)
		procDeleteObject.Call(fontHdr)
		procDeleteObject.Call(fontHint)
	}()

	winMenuState.mu.Lock()
	items := winMenuState.items
	rects := winMenuState.rects
	hoverIdx, offset, maxOffset := winMenuState.hoverIdx, winMenuState.offset, winMenuState.maxOffset
	winMenuState.mu.Unlock()

	for i, it := range items {
		if i >= len(rects) {
			break
		}
		irc := rects[i]
		irc.Top -= offset
		irc.Bottom -= offset
		if irc.Bottom <= 0 || irc.Top >= h {
			continue
		}
		if it.Separator {
			sepY := (irc.Top + irc.Bottom) / 2
			sepRC := winRect{Left: sc(1), Top: sepY, Right: w - sc(1), Bottom: sepY + 1}
			fillWinChromeRect(memDC, sepRC, cBorder)
			continue
		}
		if it.Header {
			procSelectObject.Call(memDC, fontHdr)
			hdrRC := winRect{Left: irc.Left + sc(8), Top: irc.Top + sc(2), Right: irc.Right - sc(8), Bottom: irc.Bottom}
			drawWinText(memDC, it.Label, hdrRC, cMuted, dtSingleLine|dtVCenter|dtLeft|dtNoPrefix)
			continue
		}
		fill := cBg
		if i == hoverIdx {
			fill = cHover
			if it.Danger {
				fill = cDangerBg
			}
		}
		if fill = winControlColor(hwnd, i, fill); fill != cBg {
			drawWinRoundBox(memDC, irc, sc(4), fill, 0, false)
		}
		if it.Checked {
			procSelectObject.Call(memDC, fontReg)
			chkRC := winRect{Left: irc.Left + sc(6), Top: irc.Top, Right: irc.Left + sc(22), Bottom: irc.Bottom}
			drawWinText(memDC, "✓", chkRC, cText, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
		}
		fg := cText
		if it.Danger {
			fg = cDanger
		}
		procSelectObject.Call(memDC, fontReg)
		lblRight := irc.Right - sc(10)
		if it.Hint != "" {
			procSelectObject.Call(memDC, fontHint)
			hw := measureWinText(memDC, it.Hint) + sc(12)
			hintRC := winRect{Left: irc.Right - hw - sc(6), Top: irc.Top, Right: irc.Right - sc(8), Bottom: irc.Bottom}
			drawWinText(memDC, it.Hint, hintRC, cMuted, dtSingleLine|dtVCenter|dtLeft|dtNoPrefix)
			lblRight = hintRC.Left - sc(6)
			procSelectObject.Call(memDC, fontReg)
		}
		lblRC := winRect{Left: irc.Left + sc(24), Top: irc.Top, Right: lblRight, Bottom: irc.Bottom}
		drawWinText(memDC, it.Label, lblRC, fg, dtSingleLine|dtVCenter|dtLeft|dtEndEllipsis|dtNoPrefix)
	}

	if maxOffset > 0 {
		thumbH := max(sc(12), h*h/(h+maxOffset))
		y := offset * (h - thumbH) / maxOffset
		fillWinChromeRect(memDC, winRect{Left: w - sc(4), Top: y, Right: w - sc(2), Bottom: y + thumbH}, cMuted)
	}
	if !endWinChrome(memDC, hwnd) {
		return
	}
	procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, 0x00CC0020)
}

func (state *winShadcnMenuState) key(key uintptr) {
	switch key {
	case 0x1B: // Escape
		state.done = true
	case 0x0D, 0x20: // Enter, Space
		if state.hoverIdx >= 0 {
			state.selected = state.items[state.hoverIdx].Cmd
			state.done = true
		}
	case 0x26, 0x28: // Up, Down
		n, i, step := len(state.items), state.hoverIdx, 1
		if key == 0x26 {
			step = -1
			if i < 0 {
				i = 0
			}
		}
		for range n {
			i = (n + i + step) % n
			if state.items[i].Header || state.items[i].Separator {
				continue
			}
			state.hoverIdx = i
			rc := state.rects[i]
			state.offset = max(0, min(state.maxOffset, min(rc.Top, max(state.offset, rc.Bottom-state.viewport))))
			break
		}
	}
}

func winShadcnMenuProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	if handleMotionEvent(hwnd, uintptr(msg), wParam) {
		return 0
	}
	switch msg {
	case wmSetCursor:
		cur, _, _ := procLoadCursorW.Call(0, 32649) // IDC_HAND
		procSetCursor.Call(cur)
		return 1
	case wmPaint:
		paintWinShadcnMenu(hwnd)
		return 0
	case wmMouseMove:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		winMenuState.mu.Lock()
		next := -1
		for i, rc := range winMenuState.rects {
			if !winMenuState.items[i].Separator && !winMenuState.items[i].Header && ptInRect(rc, x, y+winMenuState.offset) {
				next = i
				break
			}
		}
		changed := next != winMenuState.hoverIdx
		winMenuState.hoverIdx = next
		winMenuState.mu.Unlock()
		if changed {
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		tme := trackMouseEventStruct{
			CbSize:    uint32(unsafe.Sizeof(trackMouseEventStruct{})),
			DwFlags:   0x00000002,
			HwndTrack: hwnd,
		}
		procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
		return 0
	case wmMouseLeave:
		winMenuState.mu.Lock()
		changed := winMenuState.hoverIdx != -1
		winMenuState.hoverIdx = -1
		winMenuState.mu.Unlock()
		if changed {
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		winMenuState.mu.Lock()
		for i, rc := range winMenuState.rects {
			if !winMenuState.items[i].Separator && !winMenuState.items[i].Header && ptInRect(rc, x, y+winMenuState.offset) {
				winMenuState.selected = winMenuState.items[i].Cmd
				break
			}
		}
		winMenuState.done = true
		winMenuState.mu.Unlock()
		return 0
	case wmMouseWheel:
		delta := int32(int16(wParam>>16)) * scaleDPI(48, winDPI(hwnd)) / 120
		winMenuState.mu.Lock()
		winMenuState.offset = max(0, min(winMenuState.maxOffset, winMenuState.offset-delta))
		winMenuState.hoverIdx = -1
		winMenuState.mu.Unlock()
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmKeyDown:
		winMenuState.mu.Lock()
		winMenuState.key(wParam)
		winMenuState.mu.Unlock()
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmKillFocus:
		winMenuState.mu.Lock()
		winMenuState.done = true
		winMenuState.mu.Unlock()
		return 0
	case wmActivate:
		if (wParam & 0xFFFF) == 0 { // WA_INACTIVE
			winMenuState.mu.Lock()
			winMenuState.done = true
			winMenuState.mu.Unlock()
		}
		return 0
	case wmDestroy:
		winMenuState.mu.Lock()
		if winMenuState.hwnd == hwnd {
			winMenuState.done = true
		}
		winMenuState.mu.Unlock()
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func showShadcnWinMenu(parentHwnd uintptr, anchor winRect, items []winMenuItem) {
	if sel := pickWinMenu(parentHwnd, anchor, items); sel != 0 {
		handleWinCommand(parentHwnd, sel)
	}
}

func pickWinMenu(parentHwnd uintptr, anchor winRect, items []winMenuItem) uintptr {
	if parentHwnd == 0 || len(items) == 0 {
		return 0
	}
	winMenuState.mu.Lock()
	// The popup's message loop also dispatches clicks to the toolbar. Close
	// the existing popup when such a click tries to open another one.
	if winMenuState.parent != 0 {
		winMenuState.done = true
		winMenuState.mu.Unlock()
		return 0
	}
	winMenuState.parent = parentHwnd
	winMenuState.hoverIdx = -1
	winMenuState.selected = 0
	winMenuState.done = false
	winMenuState.mu.Unlock()
	defer func() {
		winMenuState.mu.Lock()
		winMenuState.parent = 0
		winMenuState.hwnd = 0
		winMenuState.items = nil
		winMenuState.rects = nil
		winMenuState.dwmBorder = false
		winMenuState.mu.Unlock()
	}()

	registerWinShadcnMenuClass()
	dpi := winDPI(parentHwnd)
	sc := func(v int32) int32 { return scaleDPI(v, dpi) }

	pad := sc(5)
	rowH := sc(24)
	hdrH := sc(19)
	sepH := sc(7)
	menuW := sc(244)
	if English() {
		menuW = sc(292)
	} else {
		for _, item := range items {
			if item.Hint != "" {
				menuW = sc(256)
				break
			}
		}
	}

	y := pad
	rects := make([]winRect, len(items))
	for i, it := range items {
		if it.Separator {
			rects[i] = winRect{Left: pad, Top: y, Right: menuW - pad, Bottom: y + sepH}
			y += sepH
		} else if it.Header {
			rects[i] = winRect{Left: pad, Top: y, Right: menuW - pad, Bottom: y + hdrH}
			y += hdrH
		} else {
			rects[i] = winRect{Left: pad, Top: y, Right: menuW - pad, Bottom: y + rowH}
			y += rowH
		}
	}
	menuH := y + pad

	pt := winPoint{X: anchor.Left, Y: anchor.Bottom + sc(4)}
	procClientToScreen.Call(parentHwnd, uintptr(unsafe.Pointer(&pt)))

	// Clamp to the current monitor's work area (supports multi-monitor & negative coordinates)
	work := winRect{Left: 0, Top: 0}
	if hMon, _, _ := procMonitorFromWindow.Call(parentHwnd, 2); hMon != 0 { // MONITOR_DEFAULTTONEAREST
		var mi winMonitorInfo
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		if ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			work = mi.RcWork
		}
	}
	if work.Right <= work.Left || work.Bottom <= work.Top {
		sw, _, _ := procGetSystemMetrics.Call(0)
		sh, _, _ := procGetSystemMetrics.Call(1)
		work = winRect{Left: 0, Top: 0, Right: int32(sw), Bottom: int32(sh)}
	}
	margin := sc(8)
	contentH := menuH
	menuH = min(menuH, max(sc(24), work.Bottom-work.Top-2*margin))
	if pt.X+menuW > work.Right-margin {
		pt.X = work.Right - menuW - margin
	}
	if pt.X < work.Left+margin {
		pt.X = work.Left + margin
	}
	if pt.Y+menuH > work.Bottom-margin {
		pt.Y = work.Bottom - menuH - margin
	}
	if pt.Y < work.Top+margin {
		pt.Y = work.Top + margin
	}

	winMenuState.mu.Lock()
	winMenuState.items = items
	winMenuState.rects = rects
	winMenuState.offset, winMenuState.maxOffset, winMenuState.viewport = 0, contentH-menuH, menuH
	winMenuState.mu.Unlock()

	inst, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExTopmost|wsExToolWin|wsExLayered,
		uintptr(unsafe.Pointer(utf16Ptr("XDeskShadcnMenu"))),
		0,
		wsPopup,
		uintptr(pt.X), uintptr(pt.Y), uintptr(menuW), uintptr(menuH),
		parentHwnd, 0, inst, 0,
	)
	if hwnd == 0 {
		return 0
	}

	nativeBorder := applyWinPopupBorder(hwnd, curWinPalette().DwmBorder)
	winMenuState.mu.Lock()
	winMenuState.hwnd = hwnd
	winMenuState.dwmBorder = nativeBorder
	winMenuState.mu.Unlock()

	fadeWinPanel(hwnd, 255)
	procShowWindow.Call(hwnd, 5)
	procSetFocus.Call(hwnd)
	procInvalidateRect.Call(hwnd, 0, 1)

	var m winMsg
	for {
		winMenuState.mu.Lock()
		done := winMenuState.done
		winMenuState.mu.Unlock()
		if done {
			break
		}
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) == 0 {
			// Keep WM_QUIT available to the viewer's outer message loop.
			procPostQuitMessage.Call(m.WParam)
			procDestroyWindow.Call(hwnd)
			return 0
		}
		if int32(ret) < 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	procDestroyWindow.Call(hwnd)
	winMenuState.mu.Lock()
	sel := winMenuState.selected
	winMenuState.mu.Unlock()

	procSetFocus.Call(parentHwnd)
	return sel
}
