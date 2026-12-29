//go:build windows

package viewer

import (
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

type winShadcnConfirmState struct {
	mu           sync.Mutex
	active       atomic.Bool
	title        string
	desc         string
	confirmLabel string
	cancelRect   winRect
	confirmRect  winRect
	hoverBtn     int // 0=none, 1=cancel, 2=confirm
	confirmed    bool
	done         bool
	dwmBorder    bool
}

var (
	winConfirmClassOnce sync.Once
	winConfirmState     winShadcnConfirmState
)

func registerWinShadcnConfirmClass() {
	winConfirmClassOnce.Do(func() {
		inst, _, _ := procGetModuleHandleW.Call(0)
		curArrow, _, _ := procLoadCursorW.Call(0, 32512)
		wc := wndClassExW{
			Size:      uint32(unsafe.Sizeof(wndClassExW{})),
			Style:     csDropShadow,
			WndProc:   syscall.NewCallback(winShadcnConfirmProc),
			Instance:  inst,
			Cursor:    curArrow,
			ClassName: utf16Ptr("XDeskShadcnConfirm"),
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
}

func paintWinShadcnConfirm(hwnd uintptr) {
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
	cBg := pal.ConfirmBg
	cBorder := pal.ConfirmBorder
	cBtnBg := pal.ConfirmBtnBg
	cBtnHover := pal.ConfirmBtnHover
	cText := pal.TextMain
	cMuted := pal.TextMuted
	cDangerBg := pal.RedBg
	cDangerHover := pal.RedHover
	cDangerBd := pal.RedBd
	cDangerFg := pal.RedFg

	if !beginWinChrome(memDC, rc, cBg) {
		fillWinChromeRect(memDC, rc, cBg)
	}

	winConfirmState.mu.Lock()
	nativeBorder := winConfirmState.dwmBorder
	winConfirmState.mu.Unlock()
	if !nativeBorder {
		drawWinRoundBox(memDC, rc, sc(8), cBg, cBorder, true)
	}

	procSetBkMode.Call(memDC, 1)
	fontTitle := makeWinFont(sc(15), 600, "Microsoft YaHei UI")
	fontBody := makeWinFont(sc(12), 400, "Microsoft YaHei UI")
	fontBtn := makeWinFont(sc(12), 500, "Microsoft YaHei UI")
	oldFont, _, _ := procSelectObject.Call(memDC, fontTitle)
	defer func() {
		procSelectObject.Call(memDC, oldFont)
		procDeleteObject.Call(fontTitle)
		procDeleteObject.Call(fontBody)
		procDeleteObject.Call(fontBtn)
	}()

	winConfirmState.mu.Lock()
	title := winConfirmState.title
	desc := winConfirmState.desc
	confirmLbl := winConfirmState.confirmLabel
	hover := winConfirmState.hoverBtn
	cancelRC := winConfirmState.cancelRect
	confirmRC := winConfirmState.confirmRect
	winConfirmState.mu.Unlock()

	drawWinText(memDC, title, winRect{Left: sc(20), Top: sc(18), Right: w - sc(20), Bottom: sc(42)}, cText, dtSingleLine|dtVCenter|dtLeft|dtNoPrefix|dtEndEllipsis)

	procSelectObject.Call(memDC, fontBody)
	drawWinText(memDC, desc, winRect{Left: sc(20), Top: sc(46), Right: w - sc(20), Bottom: h - sc(58)}, cMuted, 0x00000010|dtNoPrefix) // DT_WORDBREAK

	procSelectObject.Call(memDC, fontBtn)
	cFill := cBtnBg
	if hover == 1 {
		cFill = cBtnHover
	}
	drawWinRoundBox(memDC, cancelRC, sc(6), winControlColor(hwnd, 1, cFill), cBorder, true)
	drawWinText(memDC, Localized("取消", "Cancel"), cancelRC, cText, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)

	okFill := cDangerBg
	if hover == 2 {
		okFill = cDangerHover
	}
	drawWinRoundBox(memDC, confirmRC, sc(6), winControlColor(hwnd, 2, okFill), cDangerBd, true)
	drawWinText(memDC, confirmLbl, confirmRC, cDangerFg, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)

	if !endWinChrome(memDC, hwnd) {
		return
	}
	procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, 0x00CC0020)
}

func winShadcnConfirmProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	if handleMotionEvent(hwnd, uintptr(msg), wParam) {
		return 0
	}
	switch msg {
	case wmSetCursor:
		winConfirmState.mu.Lock()
		h := winConfirmState.hoverBtn
		winConfirmState.mu.Unlock()
		curID := uintptr(32512) // IDC_ARROW
		if h != 0 {
			curID = 32649 // IDC_HAND
		}
		cur, _, _ := procLoadCursorW.Call(0, curID)
		procSetCursor.Call(cur)
		return 1
	case wmPaint:
		paintWinShadcnConfirm(hwnd)
		return 0
	case wmMouseMove:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		winConfirmState.mu.Lock()
		next := 0
		if ptInRect(winConfirmState.cancelRect, x, y) {
			next = 1
		} else if ptInRect(winConfirmState.confirmRect, x, y) {
			next = 2
		}
		changed := next != winConfirmState.hoverBtn
		winConfirmState.hoverBtn = next
		winConfirmState.mu.Unlock()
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
		winConfirmState.mu.Lock()
		changed := winConfirmState.hoverBtn != 0
		winConfirmState.hoverBtn = 0
		winConfirmState.mu.Unlock()
		if changed {
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		winConfirmState.mu.Lock()
		if ptInRect(winConfirmState.cancelRect, x, y) {
			winConfirmState.confirmed = false
			winConfirmState.done = true
		} else if ptInRect(winConfirmState.confirmRect, x, y) {
			winConfirmState.confirmed = true
			winConfirmState.done = true
		}
		winConfirmState.mu.Unlock()
		return 0
	case wmKeyDown:
		if wParam == 0x1B { // Esc
			winConfirmState.mu.Lock()
			winConfirmState.confirmed = false
			winConfirmState.done = true
			winConfirmState.mu.Unlock()
			return 0
		}
		if wParam == 0x0D { // Enter
			winConfirmState.mu.Lock()
			winConfirmState.confirmed = true
			winConfirmState.done = true
			winConfirmState.mu.Unlock()
			return 0
		}
	case wmKillFocus, wmClose, wmDestroy:
		winConfirmState.mu.Lock()
		winConfirmState.confirmed = false
		winConfirmState.done = true
		winConfirmState.mu.Unlock()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func showShadcnWinConfirm(parentHwnd uintptr, title, desc, confirmLabel string) bool {
	if !winConfirmState.active.CompareAndSwap(false, true) {
		return false
	}
	defer winConfirmState.active.Store(false)
	registerWinShadcnConfirmClass()
	dpi := winDPI(parentHwnd)
	sc := func(v int32) int32 { return scaleDPI(v, dpi) }

	w, h := sc(360), sc(150)
	var pr winRect
	procGetWindowRect.Call(parentHwnd, uintptr(unsafe.Pointer(&pr)))
	px := pr.Left + ((pr.Right-pr.Left)-w)/2
	py := pr.Top + ((pr.Bottom-pr.Top)-h)/2

	bounds := fitWinBounds(px, py, w, h, winMonitorBounds(parentHwnd, false), sc(8))
	px, py = bounds.Left, bounds.Top
	w, h = bounds.Right-bounds.Left, bounds.Bottom-bounds.Top

	btnH := sc(30)
	btnY := h - sc(18) - btnH
	okW := sc(84)
	if English() {
		okW = sc(124)
	}
	cancelW := min(sc(72), (w-sc(48))/2)
	okW = min(okW, w-sc(48)-cancelW)
	okRC := winRect{Left: w - sc(20) - okW, Top: btnY, Right: w - sc(20), Bottom: btnY + btnH}
	cancelRC := winRect{Left: okRC.Left - sc(8) - cancelW, Top: btnY, Right: okRC.Left - sc(8), Bottom: btnY + btnH}

	winConfirmState.mu.Lock()
	winConfirmState.title = title
	winConfirmState.desc = desc
	winConfirmState.confirmLabel = confirmLabel
	winConfirmState.cancelRect = cancelRC
	winConfirmState.confirmRect = okRC
	winConfirmState.hoverBtn = 0
	winConfirmState.confirmed = false
	winConfirmState.done = false
	winConfirmState.mu.Unlock()

	inst, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExTopmost|wsExToolWin|wsExLayered,
		uintptr(unsafe.Pointer(utf16Ptr("XDeskShadcnConfirm"))),
		0,
		wsPopup,
		uintptr(px), uintptr(py), uintptr(w), uintptr(h),
		parentHwnd, 0, inst, 0,
	)
	if hwnd == 0 {
		return false
	}
	nativeBorder := applyWinPopupBorder(hwnd, curWinPalette().DwmBorder)
	winConfirmState.mu.Lock()
	winConfirmState.dwmBorder = nativeBorder
	winConfirmState.mu.Unlock()

	fadeWinPanel(hwnd, 255)
	procShowWindow.Call(hwnd, 5)
	procSetFocus.Call(hwnd)
	procInvalidateRect.Call(hwnd, 0, 1)

	var m winMsg
	for {
		winConfirmState.mu.Lock()
		done := winConfirmState.done
		winConfirmState.mu.Unlock()
		if done {
			break
		}
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) == 0 {
			procPostQuitMessage.Call(m.WParam)
		}
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	winConfirmState.mu.Lock()
	ok := winConfirmState.done && winConfirmState.confirmed
	winConfirmState.dwmBorder = false
	winConfirmState.mu.Unlock()
	procDestroyWindow.Call(hwnd)
	procSetFocus.Call(parentHwnd)
	return ok
}
