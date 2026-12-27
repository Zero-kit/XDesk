//go:build windows

package viewer

import (
	"fmt"
	"slices"

	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dwmapiDLL                    = windows.NewLazySystemDLL("dwmapi.dll")
	gdi32DLL                     = windows.NewLazySystemDLL("gdi32.dll")
	uxthemeDLL                   = windows.NewLazySystemDLL("uxtheme.dll")
	procDwmSetWindowAttribute    = dwmapiDLL.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrameIntoClient = dwmapiDLL.NewProc("DwmExtendFrameIntoClientArea")

	procBeginPaint     = user32DLL.NewProc("BeginPaint")
	procEndPaint       = user32DLL.NewProc("EndPaint")
	procInvalidateRect = user32DLL.NewProc("InvalidateRect")
	procFillRect       = user32DLL.NewProc("FillRect")
	procDrawTextW      = user32DLL.NewProc("DrawTextW")

	procGetDpiForWindow   = user32DLL.NewProc("GetDpiForWindow")
	procTrackMouseEvent   = user32DLL.NewProc("TrackMouseEvent")
	procMoveWindow        = user32DLL.NewProc("MoveWindow")
	procSetFocus          = user32DLL.NewProc("SetFocus")
	procIsZoomed          = user32DLL.NewProc("IsZoomed")
	procScreenToClient    = user32DLL.NewProc("ScreenToClient")
	procGetSystemMetricsD = user32DLL.NewProc("GetSystemMetricsForDpi")

	procCreateCompatibleDC     = gdi32DLL.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32DLL.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32DLL.NewProc("SelectObject")
	procDeleteObject           = gdi32DLL.NewProc("DeleteObject")
	procDeleteDC               = gdi32DLL.NewProc("DeleteDC")
	procCreateSolidBrush       = gdi32DLL.NewProc("CreateSolidBrush")
	procCreatePen              = gdi32DLL.NewProc("CreatePen")
	procRoundRect              = gdi32DLL.NewProc("RoundRect")
	procRectangle              = gdi32DLL.NewProc("Rectangle")
	procEllipse                = gdi32DLL.NewProc("Ellipse")
	procMoveToEx               = gdi32DLL.NewProc("MoveToEx")
	procLineTo                 = gdi32DLL.NewProc("LineTo")
	procGetStockObject         = gdi32DLL.NewProc("GetStockObject")
	procCreateFontW            = gdi32DLL.NewProc("CreateFontW")
	procSetBkMode              = gdi32DLL.NewProc("SetBkMode")
	procSetTextColor           = gdi32DLL.NewProc("SetTextColor")
	procGetTextExtentPoint32W  = gdi32DLL.NewProc("GetTextExtentPoint32W")
	procBitBlt                 = gdi32DLL.NewProc("BitBlt")
)

const (
	wmPaint      = 0x000F
	wmNCCalcSize = 0x0083
	wmNCHitTest  = 0x0084
	wmMouseLeave = 0x02A3

	wsChild = 0x40000000

	htClient   = 1
	htCaption  = 2
	htTop      = 12
	htTopLeft  = 13
	htTopRight = 14

	dtSingleLine  = 0x00000020
	dtVCenter     = 0x00000004
	dtCenter      = 0x00000001
	dtLeft        = 0x00000000
	dtEndEllipsis = 0x00008000
	dtNoPrefix    = 0x00000800

	barHitNone = iota
	barHitDisplay
	barHitExtend
	barHitTransport
	barHitQualEco
	barHitQualBal
	barHitQualOrg
	barHitFPS30
	barHitFPS60
	barHitFPS120
	barHitFPS144
	barHitShortcut
	barHitClip
	barHitAudio
	barHitFullscreen
	barHitDisconnect
	barHitWinMin
	barHitWinMax
	barHitWinClose
	barHitResumeControl
	barHitVideoPrefs
)

type dwmMargins struct {
	Left, Right, Top, Bottom int32
}

type paintStruct struct {
	Hdc        uintptr
	Erase      int32
	RcPaint    winRect
	Restore    int32
	IncUpdate  int32
	RgbReserve [32]byte
}

type winSize struct {
	CX, CY int32
}

type trackMouseEventStruct struct {
	CbSize      uint32
	DwFlags     uint32
	HwndTrack   uintptr
	DwHoverTime uint32
}

type barItem struct {
	display *DisplayTab
	remove  bool
	tip     string
	id      int
	rect    winRect
}

func rgbColor(r, g, b byte) uintptr {
	return uintptr(uint32(r) | (uint32(g) << 8) | (uint32(b) << 16))
}

func winDPI(hwnd uintptr) int32 {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		d, _, _ := procGetDpiForWindow.Call(hwnd)
		if d >= 72 && d <= 480 {
			return int32(d)
		}
	}
	return 96
}

func isWinMaximized(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsZoomed.Call(hwnd)
	return r != 0
}

func winMetricDPI(index int32, dpi int32) int32 {
	if procGetSystemMetricsD.Find() == nil {
		v, _, _ := procGetSystemMetricsD.Call(uintptr(index), uintptr(dpi))
		return int32(v)
	}
	v, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int32(v)
}

func winResizeBorderY(hwnd uintptr) int32 {
	dpi := winDPI(hwnd)
	// SM_CYSIZEFRAME (33) + SM_CXPADDEDBORDER (92)
	return winMetricDPI(33, dpi) + winMetricDPI(92, dpi)
}

var winMenuThemeMode uintptr

func setWinMenuTheme(dark bool) {
	mode := uintptr(3) // ForceLight
	if dark {
		mode = 2 // ForceDark
	}
	if winMenuThemeMode == mode {
		return
	}
	winMenuThemeMode = mode
	// uxtheme.dll undocumented ordinals on Win10 1903+ / Win11:
	// #135 SetPreferredAppMode, #136 FlushMenuThemes()
	if windows.RtlGetVersion().BuildNumber < 18362 || uxthemeDLL.Load() != nil {
		return
	}
	if h := uxthemeDLL.Handle(); h != 0 {
		if p135, err := windows.GetProcAddressByOrdinal(windows.Handle(h), 135); err == nil && p135 != 0 {
			_, _, _ = syscall.SyscallN(p135, mode)
		}
		if p136, err := windows.GetProcAddressByOrdinal(windows.Handle(h), 136); err == nil && p136 != 0 {
			_, _, _ = syscall.SyscallN(p136)
		}
	}
}

func enableWinDarkTitleBar(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	pal := curWinPalette()
	setWinMenuTheme(pal.Dark)
	if procDwmSetWindowAttribute.Find() == nil {
		dark := int32(0)
		if pal.Dark {
			dark = 1
		}
		r, _, _ := procDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
		if r != 0 {
			procDwmSetWindowAttribute.Call(hwnd, 19, uintptr(unsafe.Pointer(&dark)), 4)
		}
		// Win11 native rounded corners (DWMWCP_ROUND = 2) + matching border/caption color.
		corner := int32(2)
		procDwmSetWindowAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&corner)), 4)
		borderCol := pal.DwmBorder
		procDwmSetWindowAttribute.Call(hwnd, 34, uintptr(unsafe.Pointer(&borderCol)), 4)
		captionCol := pal.DwmCaption
		procDwmSetWindowAttribute.Call(hwnd, 35, uintptr(unsafe.Pointer(&captionCol)), 4)
	}
	// Extend 1px top DWM frame so borderless custom titlebar keeps native drop shadow.
	if procDwmExtendFrameIntoClient.Find() == nil {
		margins := dwmMargins{Top: 1}
		procDwmExtendFrameIntoClient.Call(hwnd, uintptr(unsafe.Pointer(&margins)))
	}
}

func drawWinCaptionButton(hdc uintptr, rc winRect, id int, hoverID int, maximized bool, pal winThemePalette, sc func(int32) int32) {
	fg := pal.CapFg
	if hoverID == id {
		var bg uintptr
		if id == barHitWinClose {
			bg = rgbColor(220, 38, 38) // #DC2626 matching web WindowControls hover:bg-error
			fg = rgbColor(255, 255, 255)
		} else {
			bg = pal.CapHoverBg
			fg = pal.CapHoverFg
		}
		drawWinRoundBox(hdc, rc, sc(4), bg, 0, false)
	}

	cx := (rc.Left + rc.Right) / 2
	cy := (rc.Top + rc.Bottom) / 2
	s := sc(4) // compact crisp icon matching Lucide w-3.5 / w-3 in main WindowControls
	if id == barHitWinMin || id == barHitWinClose {
		s = sc(5)
	}
	penW := sc(1)
	if penW < 1 {
		penW = 1
	}
	if chrome.dc == hdc {
		line := func(x, y, x2, y2 int32) { chromeLine(hdc, x, y, x2, y2, penW, fg) }
		box := func(l, t, r, b int32) { line(l, t, r, t); line(r, t, r, b); line(r, b, l, b); line(l, b, l, t) }
		switch id {
		case barHitWinMin:
			line(cx-s, cy, cx+s, cy)
		case barHitWinMax:
			if maximized {
				off := sc(2)
				line(cx-s+off, cy-s, cx+s, cy-s)
				line(cx+s, cy-s, cx+s, cy+s-off)
				box(cx-s, cy-s+off, cx+s-off, cy+s)
			} else {
				box(cx-s, cy-s, cx+s, cy+s)
			}
		case barHitWinClose:
			line(cx-s, cy-s, cx+s, cy+s)
			line(cx+s, cy-s, cx-s, cy+s)
		}
		return
	}
	pen, _, _ := procCreatePen.Call(0, uintptr(penW), fg)
	nullBrush, _, _ := procGetStockObject.Call(5) // NULL_BRUSH
	oldP, _, _ := procSelectObject.Call(hdc, pen)
	oldB, _, _ := procSelectObject.Call(hdc, nullBrush)

	switch id {
	case barHitWinMin:
		procMoveToEx.Call(hdc, uintptr(cx-s), uintptr(cy), 0)
		procLineTo.Call(hdc, uintptr(cx+s+1), uintptr(cy))
	case barHitWinMax:
		if maximized {
			off := sc(2)
			// Back square (top-right)
			procMoveToEx.Call(hdc, uintptr(cx-s+off), uintptr(cy-s+off), 0)
			procLineTo.Call(hdc, uintptr(cx-s+off), uintptr(cy-s))
			procLineTo.Call(hdc, uintptr(cx+s), uintptr(cy-s))
			procLineTo.Call(hdc, uintptr(cx+s), uintptr(cy+s-off))
			procLineTo.Call(hdc, uintptr(cx+s-off), uintptr(cy+s-off))
			// Front square (bottom-left)
			procRectangle.Call(hdc, uintptr(cx-s), uintptr(cy-s+off), uintptr(cx+s-off+1), uintptr(cy+s+1))
		} else {
			procRectangle.Call(hdc, uintptr(cx-s), uintptr(cy-s), uintptr(cx+s+1), uintptr(cy+s+1))
		}
	case barHitWinClose:
		procMoveToEx.Call(hdc, uintptr(cx-s), uintptr(cy-s), 0)
		procLineTo.Call(hdc, uintptr(cx+s+1), uintptr(cy+s+1))
		procMoveToEx.Call(hdc, uintptr(cx+s), uintptr(cy-s), 0)
		procLineTo.Call(hdc, uintptr(cx-s-1), uintptr(cy+s+1))
	}

	procSelectObject.Call(hdc, oldP)
	procSelectObject.Call(hdc, oldB)
	procDeleteObject.Call(pen)
}

func makeWinFont(height int32, weight int32, face string) uintptr {
	f, _, _ := procCreateFontW.Call(
		uintptr(-height), 0, 0, 0,
		uintptr(weight), 0, 0, 0,
		1, 0, 0, 5, 0, // DEFAULT_CHARSET, CLEARTYPE_QUALITY
		uintptr(unsafe.Pointer(utf16Ptr(face))),
	)
	return f
}

func measureWinText(hdc uintptr, s string) int32 {
	if s == "" {
		return 0
	}
	u16, err := windows.UTF16FromString(s)
	if err != nil || len(u16) <= 1 {
		return 0
	}
	if width, ok := measureChromeText(hdc, u16); ok {
		return width
	}
	var sz winSize
	procGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&sz)))
	return sz.CX
}

func drawWinText(hdc uintptr, s string, rc winRect, color uintptr, flags uintptr) {
	if s == "" || rc.Right <= rc.Left {
		return
	}
	u16, err := windows.UTF16FromString(s)
	if err != nil || len(u16) <= 1 {
		return
	}
	if chromeText(hdc, u16, rc, color, flags) {
		return
	}
	procSetTextColor.Call(hdc, color)
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&rc)), flags)
}

func drawWinRoundBox(hdc uintptr, rc winRect, radius int32, fillColor uintptr, borderColor uintptr, hasBorder bool) {
	if chromeRoundBox(hdc, rc, radius, fillColor, borderColor, hasBorder) {
		return
	}
	brush, _, _ := procCreateSolidBrush.Call(fillColor)
	var pen uintptr
	if hasBorder {
		pen, _, _ = procCreatePen.Call(0, 1, borderColor) // PS_SOLID
	} else {
		pen, _, _ = procCreatePen.Call(5, 0, 0) // PS_NULL
	}
	oldB, _, _ := procSelectObject.Call(hdc, brush)
	oldP, _, _ := procSelectObject.Call(hdc, pen)
	procRoundRect.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right), uintptr(rc.Bottom), uintptr(radius*2), uintptr(radius*2))
	procSelectObject.Call(hdc, oldB)
	procSelectObject.Call(hdc, oldP)
	procDeleteObject.Call(brush)
	procDeleteObject.Call(pen)
}

func ptInRect(rc winRect, x, y int32) bool {
	return x >= rc.Left && x < rc.Right && y >= rc.Top && y < rc.Bottom
}

func hitTestWinBar(x, y int32) int {
	winUI.mu.Lock()
	defer winUI.mu.Unlock()
	for _, it := range winUI.barItems {
		if ptInRect(it.rect, x, y) {
			return it.id
		}
	}
	return barHitNone
}

func paintWinToolbar(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var client winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client)))
	w := client.Right - client.Left
	winUI.mu.Lock()
	fs := winUI.fullscreen
	owner, overlay := winUI.hwnd, winUI.fsBarHwnd
	if fs && hwnd != overlay {
		winUI.mu.Unlock()
		return
	}
	baseTitle := winUI.baseTitle
	tabs := visibleWinDisplays(winUI.displayTabs)
	inventory := winUI.displayTabs
	allTabs := len(inventory)
	hiddenDisplays := allTabs - len(tabs)
	session := winUI.sess
	statusText := winUI.statusText
	statsText := winUI.statsText
	qual := winUI.quality
	fps := winUI.fps
	maxFPS := winUI.maxFPS
	audioOn := winUI.audioOn
	keysCaptured := winUI.captureSysKeys && (session == nil || !session.ViewOnly())
	pointerLocked := winUI.cursorLocked
	hoverID := winUI.hoverBarID
	iconSm := winUI.iconSm
	r := winUI.renderer
	winUI.mu.Unlock()
	if session != nil && session.ViewOnly() {
		baseTitle += " · " + Localized("仅观看", "View only")
	}

	dpi := winDPI(hwnd)
	h := winToolbarLayout(fs, overlay != 0, dpi).barHeight
	if w <= 0 || h <= 0 {
		syncDisplayTips(hwnd, nil)
		return
	}

	motionFor(hwnd).barHeight = h
	sc := func(v int32) int32 { return scaleDPI(v, dpi) }

	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	oldBmp, _, _ := procSelectObject.Call(memDC, bmp)
	defer func() {
		procSelectObject.Call(memDC, oldBmp)
		procDeleteObject.Call(bmp)
		procDeleteDC.Call(memDC)
	}()

	// Dynamic shadcn Zinc palette (syncs with main client Light/Dark/System theme)
	pal := curWinPalette()
	cBarBg := pal.BarBg
	cSep := pal.Sep
	cPillBg := pal.PillBg
	cPillHover := pal.PillHover
	cPillBorder := pal.PillBorder
	cTrackBg := pal.TrackBg
	cActiveBg := pal.ActiveBg
	cActiveFg := pal.ActiveFg
	cTextMain := pal.TextMain
	cTextMuted := pal.TextMuted
	cGreen := pal.Green
	cRedBg := pal.RedBg
	cRedHover := pal.RedHover
	cRedBd := pal.RedBd
	cRedFg := pal.RedFg
	cGrayDot := pal.GrayDot

	barRect := winRect{Left: 0, Top: 0, Right: w, Bottom: h}
	if !beginWinChrome(memDC, barRect, cBarBg) {
		fillWinChromeRect(memDC, barRect, cBarBg)
	}

	sepRect := winRect{Left: 0, Top: h - 1, Right: w, Bottom: h}
	fillWinChromeRect(memDC, sepRect, cSep)

	procSetBkMode.Call(memDC, 1) // TRANSPARENT

	fontSemi := makeWinFont(sc(13), 700, "Microsoft YaHei UI")
	fontReg := makeWinFont(sc(13), 400, "Microsoft YaHei UI")
	defer func() {
		procDeleteObject.Call(fontSemi)
		procDeleteObject.Call(fontReg)
	}()

	items := make([]barItem, 0, 17)
	pillY := (h - sc(26)) / 2
	pillH := sc(26)
	rad := sc(6)

	// --- Rounded window control buttons matching main app WindowControls ---
	capW := sc(28)
	capGap := sc(2)
	maximized := isWinMaximized(owner)
	rx := w - sc(8)
	for i, cid := range []int{barHitWinClose, barHitWinMax, barHitWinMin} {
		rx -= capW
		rc := winRect{Left: rx, Top: pillY, Right: rx + capW, Bottom: pillY + pillH}
		drawWinCaptionButton(memDC, rc, cid, hoverID, maximized, pal, sc)
		items = append(items, barItem{id: cid, rect: rc})
		if i < 2 {
			rx -= capGap
		}
	}
	// Subtle vertical divider between XDesk controls and window buttons
	rx -= sc(8)
	divRC := winRect{Left: rx, Top: pillY + sc(4), Right: rx + 1, Bottom: pillY + pillH - sc(4)}
	fillWinChromeRect(memDC, divRC, cSep)
	rx -= sc(8)

	// --- Right group layout (right-to-left) ---
	addRightBtn := func(id int, label string, bw int32, bg, hover, bd, fg uintptr, bold bool) {
		if bold {
			procSelectObject.Call(memDC, fontSemi)
		} else {
			procSelectObject.Call(memDC, fontReg)
		}
		var textW int32
		iconW, gap := sc(6), sc(5)
		if id == barHitShortcut {
			textW = measureWinText(memDC, label)
			bw = max(sc(48), textW+2*sc(10)+gap+iconW)
		}
		rx -= bw
		rc := winRect{Left: rx, Top: pillY, Right: rx + bw, Bottom: pillY + pillH}
		fill := bg
		if hoverID == id {
			fill = hover
		}
		drawWinRoundBox(memDC, pressedWinRect(hwnd, id, rc), rad, winControlColor(hwnd, id, fill), bd, true)
		if id == barHitShortcut {
			const flags = dtSingleLine | dtVCenter | dtCenter | dtNoPrefix
			left := rc.Left + (bw-textW-gap-iconW)/2
			textRect := winRect{Left: left, Top: rc.Top, Right: left + textW, Bottom: rc.Bottom}
			drawWinText(memDC, label, textRect, fg, flags)
			x := textRect.Right + gap
			y := rc.Top + (pillH-sc(4))/2
			center := winPoint{X: x + iconW/2, Y: y + sc(4)}
			strokeWinChromeLine(memDC, winPoint{X: x, Y: y}, center, sc(1), fg)
			strokeWinChromeLine(memDC, center, winPoint{X: x + iconW, Y: y}, sc(1), fg)
		} else {
			drawWinText(memDC, label, rc, fg, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
		}
		items = append(items, barItem{id: id, rect: rc})
		rx -= sc(6)
	}

	addRightBtn(barHitDisconnect, Localized("断开", "End"), sc(46), cRedBg, cRedHover, cRedBd, cRedFg, false)
	if fs {
		addRightBtn(barHitFullscreen, Localized("退出全屏", "Exit full"), sc(64), cPillBg, cPillHover, cPillBorder, cTextMain, false)
	} else {
		addRightBtn(barHitFullscreen, Localized("全屏", "Full"), sc(46), cPillBg, cPillHover, cPillBorder, cTextMain, false)
	}
	if audioOn {
		addRightBtn(barHitAudio, Localized("声音", "Audio"), sc(48), cActiveBg, pal.ActiveHover, cActiveBg, cActiveFg, true)
	} else {
		addRightBtn(barHitAudio, Localized("声音", "Audio"), sc(48), cPillBg, cPillHover, cPillBorder, cTextMuted, false)
	}
	fixedShare := session != nil && session.fixedScreenShare()
	if !fixedShare && session != nil && session.ViewOnly() {
		addRightBtn(barHitResumeControl, Localized("仅观看", "View only"), sc(78), cActiveBg, pal.ActiveHover, cActiveBg, cActiveFg, true)
		items[len(items)-1].tip = Localized("仅观看 · 点此恢复控制", "View only · Click to resume control")
	} else if !fixedShare {
		addRightBtn(barHitClip, Localized("文件", "Files"), sc(48), cPillBg, cPillHover, cPillBorder, cTextMain, false)
	}
	toolsLabel := Localized("操作", "Tools")
	var inputHints []string
	if keysCaptured {
		inputHints = append(inputHints, Localized("系统键已拦截 · Ctrl+Alt+K 关闭", "System keys captured · Ctrl+Alt+K to release"))
	}
	if pointerLocked {
		inputHints = append(inputHints, Localized("鼠标已锁定 · Ctrl+Alt+L 解锁", "Pointer locked · Ctrl+Alt+L to unlock"))
	}
	if pointerLocked {
		addRightBtn(barHitShortcut, toolsLabel, 0, cActiveBg, pal.ActiveHover, cActiveBg, cActiveFg, true)
	} else {
		addRightBtn(barHitShortcut, toolsLabel, 0, cPillBg, cPillHover, cPillBorder, cTextMain, true)
	}
	if fixedShare {
		items[len(items)-1].tip = Localized("共享画面 · 性能与截图", "Screen share · Metrics and screenshots")
	} else if len(inputHints) != 0 {
		items[len(items)-1].tip = strings.Join(inputHints, "\n")
	} else {
		items[len(items)-1].tip = Localized("快捷键、显示、键鼠与电源操作", "Shortcuts, display, input and power")
	}

	if !fixedShare && rx < sc(480) {
		// A high-DPI work area can be narrower than the normal minimum.
		addRightBtn(barHitVideoPrefs, Localized("画质 ▾", "Video ▾"), sc(64), cPillBg, cPillHover, cPillBorder, cTextMain, false)
		items[len(items)-1].tip = Localized("画质与帧率", "Quality and frame rate")
	} else if !fixedShare {
		// FPS segmented control (hide options above the active display's refresh rate)
		allFpsDefs := []struct {
			id  int
			val int
			lbl string
			w   int32
		}{
			{barHitFPS30, 30, "30", sc(25)},
			{barHitFPS60, 60, "60", sc(25)},
			{barHitFPS120, 120, "120", sc(30)},
			{barHitFPS144, 144, "144", sc(30)},
		}
		fpsDefs := allFpsDefs[:0]
		var fpsTrackW int32 = sc(6)
		for _, fd := range allFpsDefs {
			if winFPSAvailable(fd.val, maxFPS) {
				fpsDefs = append(fpsDefs, fd)
				fpsTrackW += fd.w
			}
		}
		rx -= fpsTrackW
		fpsTrack := winRect{Left: rx, Top: pillY, Right: rx + fpsTrackW, Bottom: pillY + pillH}
		drawWinRoundBox(memDC, fpsTrack, rad, cTrackBg, cPillBorder, true)
		fx := fpsTrack.Left + sc(3)
		for _, fd := range fpsDefs {
			rc := winRect{Left: fx, Top: pillY + sc(3), Right: fx + fd.w, Bottom: pillY + pillH - sc(3)}
			active := fps == fd.val
			fill, fg := cTrackBg, cTextMuted
			procSelectObject.Call(memDC, fontReg)
			if active {
				fill, fg = cActiveBg, cActiveFg
				procSelectObject.Call(memDC, fontSemi)
			} else if hoverID == fd.id {
				fill = cPillHover
			}
			drawWinRoundBox(memDC, pressedWinRect(hwnd, fd.id, rc), sc(4), winControlColor(hwnd, fd.id, fill), 0, false)
			drawWinText(memDC, fd.lbl, rc, winControlColor(hwnd, -fd.id, fg), dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
			items = append(items, barItem{id: fd.id, rect: rc, tip: fd.lbl + " FPS"})
			fx += fd.w
		}
		rx -= sc(8)

		// Quality segmented control
		qualTrackW := sc(132)
		rx -= qualTrackW
		qualTrack := winRect{Left: rx, Top: pillY, Right: rx + qualTrackW, Bottom: pillY + pillH}
		drawWinRoundBox(memDC, qualTrack, rad, cTrackBg, cPillBorder, true)
		qualDefs := []struct {
			id  int
			key string
			lbl string
		}{
			{barHitQualEco, "eco", Localized("省流", "Eco")},
			{barHitQualBal, "balanced", Localized("均衡", "Bal.")},
			{barHitQualOrg, "original", Localized("原画", "Orig.")},
		}
		qx := qualTrack.Left + sc(3)
		qw := sc(42)
		for _, qd := range qualDefs {
			rc := winRect{Left: qx, Top: pillY + sc(3), Right: qx + qw, Bottom: pillY + pillH - sc(3)}
			active := qual == qd.key
			fill, fg := cTrackBg, cTextMuted
			procSelectObject.Call(memDC, fontReg)
			if active {
				fill, fg = cActiveBg, cActiveFg
				procSelectObject.Call(memDC, fontSemi)
			} else if hoverID == qd.id {
				fill = cPillHover
			}
			drawWinRoundBox(memDC, pressedWinRect(hwnd, qd.id, rc), sc(4), winControlColor(hwnd, qd.id, fill), 0, false)
			drawWinText(memDC, qd.lbl, rc, winControlColor(hwnd, -qd.id, fg), dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
			items = append(items, barItem{id: qd.id, rect: rc})
			qx += qw
		}
	}
	rightBound := rx - sc(12)

	// --- Left group layout ---
	lx := sc(12)
	iconS := sc(16)
	icon := loadWinToolbarIcon(iconS, iconSm)
	iconX := lx
	if icon != 0 {
		lx += iconS + sc(8)
	}
	shortName := strings.TrimSpace(strings.TrimPrefix(baseTitle, "XDesk — "))
	if shortName == "" {
		shortName = "XDesk"
	}
	procSelectObject.Call(memDC, fontSemi)
	devW := measureWinText(memDC, shortName) + sc(4)
	if devW > sc(130) {
		devW = sc(130)
	}
	if devW < sc(40) {
		devW = sc(40)
	}
	canExtend := session != nil && !session.ViewOnly() && session.RemoteOS() == "windows"
	canExtend = canExtend && canAddManagedDisplay(inventory)
	busy := session.displayBusy()
	displayHint := Localized("选择显示器或在新窗口打开", "Select a display or open in a new window")
	if hiddenDisplays > 0 {
		displayHint += " · " + fmt.Sprintf(Localized("有 %d 块屏幕已隐藏", "%d hidden displays"), hiddenDisplays)
	}
	if busy != "" {
		displayHint += " · " + busy
	}

	showDisplays := len(tabs) > 0 && (allTabs > 1 || canExtend || tabs[0].Managed || busy != "")
	extra := sc(30)
	if canExtend || busy != "" {
		extra += sc(28)
	}
	devW, displaySpace := winLeftGroupWidths(rightBound-lx, devW, showDisplays, dpi)
	if devW > 0 {
		devRect := winRect{Left: lx, Top: 0, Right: lx + devW, Bottom: h}
		drawWinText(memDC, shortName, devRect, cTextMain, dtSingleLine|dtVCenter|dtLeft|dtEndEllipsis|dtNoPrefix)
		lx += devW + sc(10)
	}

	if showDisplays {
		count := int32(len(tabs))
		menuW := sc(24)
		tw := min(sc(124), (displaySpace-extra)/count)
		if tw >= sc(30) {
			track := winRect{Left: lx, Top: pillY, Right: lx + tw*count + extra, Bottom: pillY + pillH}
			drawWinRoundBox(memDC, track, rad, cTrackBg, cPillBorder, true)
			lx += sc(3)
			for i, t := range tabs {
				id := 10000 + i
				rc := winRect{Left: lx, Top: pillY + sc(3), Right: lx + tw, Bottom: pillY + pillH - sc(3)}
				fill, fg := cTrackBg, cTextMuted
				procSelectObject.Call(memDC, fontReg)
				if t.Active {
					fill, fg = cActiveBg, cActiveFg
					procSelectObject.Call(memDC, fontSemi)
				} else if hoverID == id || hoverID == 20000+i {
					fill = cPillHover
				}
				drawWinRoundBox(memDC, pressedWinRect(hwnd, id, rc), sc(4), winControlColor(hwnd, id, fill), 0, false)
				labelRC := rc
				if session != nil && !session.ViewOnly() && t.Managed && t.Virtual && t.Removable && allTabs > 1 && busy == "" && (t.Active || hoverID == id || hoverID == 20000+i) {
					closeID := 20000 + i
					closeRect := rc
					closeRect.Left = rc.Right - sc(16)
					labelRC.Right = closeRect.Left
					color := fg
					if hoverID == closeID {
						color = pal.MenuDangerFg
					}
					drawWinText(memDC, "×", closeRect, color, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
					items = append(items, barItem{id: closeID, rect: closeRect, display: &tabs[i], remove: true, tip: Localized("移除副屏", "Remove display")})
				}
				label := t.Name
				if marker := t.marker(); marker != "" {
					label = marker + " " + label
				}
				drawWinText(memDC, label, labelRC, winControlColor(hwnd, -id, fg), dtSingleLine|dtVCenter|dtCenter|dtEndEllipsis|dtNoPrefix)
				items = append(items, barItem{id: id, rect: labelRC, display: &tabs[i]})

				lx += tw
			}
			if canExtend || busy != "" {
				rc := winRect{Left: lx, Top: pillY + sc(3), Right: lx + sc(28), Bottom: pillY + pillH - sc(3)}
				fill := cTrackBg
				if hoverID == barHitExtend {
					fill = cPillHover
				}
				drawWinRoundBox(memDC, pressedWinRect(hwnd, barHitExtend, rc), sc(4), winControlColor(hwnd, barHitExtend, fill), 0, false)
				label, tip := "+", Localized("添加无线副屏", "Add wireless display")
				if busy != "" {
					label, tip = "…", busy
				}
				drawWinText(memDC, label, rc, cTextMain, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
				items = append(items, barItem{id: barHitExtend, rect: rc, tip: tip})
				lx = rc.Right
			}
			rc := winRect{Left: lx, Top: pillY + sc(3), Right: lx + menuW, Bottom: pillY + pillH - sc(3)}
			fill := cTrackBg
			if hoverID == barHitDisplay {
				fill = cPillHover
			}
			drawWinRoundBox(memDC, pressedWinRect(hwnd, barHitDisplay, rc), sc(4), winControlColor(hwnd, barHitDisplay, fill), 0, false)
			procSelectObject.Call(memDC, fontReg)
			drawWinText(memDC, "▾", rc, cTextMain, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
			if hiddenDisplays > 0 {
				fillWinChromeDot(memDC, rc.Right-sc(8), rc.Top+sc(2), sc(5), cTextMain)
			}
			items = append(items, barItem{id: barHitDisplay, rect: rc, tip: displayHint})
			lx = track.Right + sc(8)
		} else if displaySpace >= sc(32) {
			rc := winRect{Left: lx, Top: pillY, Right: lx + min(sc(60), displaySpace), Bottom: pillY + pillH}
			label := "▾"
			for _, t := range tabs {
				if t.Active {
					label = "▾ " + t.Name
				}
			}
			if busy != "" {
				label = "… " + label
			} else if hiddenDisplays > 0 {
				label = "• " + label
			}
			drawWinRoundBox(memDC, rc, rad, cTrackBg, cPillBorder, true)
			drawWinText(memDC, label, rc, cTextMain, dtSingleLine|dtVCenter|dtCenter|dtEndEllipsis|dtNoPrefix)
			items = append(items, barItem{id: barHitDisplay, rect: rc, tip: displayHint})
			lx = rc.Right + sc(8)
		}
	}
	procSelectObject.Call(memDC, fontReg)

	// Status & transport capsule (content-fitted, never stretches over empty space)
	hudStr := Localized("连接中...", "Connecting…")
	connected := false
	if statusText != "" {
		hudStr = statusText
	} else if statsText != "" {
		hudStr = statsText
		connected = true
		if r != nil {
			if vw, vh := r.videoW.Load(), r.videoH.Load(); vw > 0 && vh > 0 {
				hudStr = fmt.Sprintf("%s · %d×%d", statsText, vw, vh)
			}
		}
	}
	procSelectObject.Call(memDC, fontReg)
	availW := rightBound - lx
	if availW >= sc(84) {
		textW := measureWinText(memDC, hudStr)
		pillW := textW + sc(42)
		if pillW < sc(96) {
			pillW = sc(96)
		}
		if pillW > availW {
			pillW = availW
		}
		rc := winRect{Left: lx, Top: pillY, Right: lx + pillW, Bottom: pillY + pillH}
		fill := cPillBg
		if hoverID == barHitTransport {
			fill = cPillHover
		}
		drawWinRoundBox(memDC, pressedWinRect(hwnd, barHitTransport, rc), rad, winControlColor(hwnd, barHitTransport, fill), cPillBorder, true)

		// Status dot
		dotCol := cGrayDot
		if connected {
			dotCol = cGreen
		}
		dotS := sc(7)
		dotX := rc.Left + sc(9)
		dotY := rc.Top + (pillH-dotS)/2
		fillWinChromeDot(memDC, dotX, dotY, dotS, dotCol)

		txtRC := winRect{Left: rc.Left + sc(22), Top: rc.Top, Right: rc.Right - sc(18), Bottom: rc.Bottom}
		drawWinText(memDC, hudStr, txtRC, cTextMain, dtSingleLine|dtVCenter|dtLeft|dtEndEllipsis|dtNoPrefix)

		procSelectObject.Call(memDC, fontReg)
		chevRC := winRect{Left: rc.Right - sc(18), Top: rc.Top, Right: rc.Right - sc(4), Bottom: rc.Bottom}
		drawWinText(memDC, "▾", chevRC, cTextMuted, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)

		item := barItem{id: barHitTransport, rect: rc}
		if textW > txtRC.Right-txtRC.Left {
			item.tip = hudStr
		}
		items = append(items, item)
	}

	winUI.mu.Lock()
	winUI.barItems = items
	winUI.mu.Unlock()
	if !endWinChrome(memDC, hwnd) {
		return
	}
	syncDisplayTips(hwnd, items)
	if icon != 0 {
		procDrawIconEx.Call(memDC, uintptr(iconX), uintptr((h-iconS)/2), icon, uintptr(iconS), uintptr(iconS), 0, 0, 0x0003)
	}
	procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, 0x00CC0020) // SRCCOPY
}

func handleWinBarClick(hwnd, surface uintptr, x, y int32) {
	winUI.mu.Lock()
	var hit barItem
	for _, it := range winUI.barItems {
		if ptInRect(it.rect, x, y) {
			hit = it
			break
		}
	}
	s := winUI.sess
	tabs := winUI.displayTabs
	visibleTabs := visibleWinDisplays(tabs)
	hidden := make(map[uint32]bool, len(winUI.hiddenDisplays))
	for id, isHidden := range winUI.hiddenDisplays {
		hidden[id] = isHidden
	}
	for id, isHidden := range winUI.detachedDisplays {
		hidden[id] = isHidden
	}
	tr := winUI.transport
	quality, fps, maxFPS := winUI.quality, winUI.fps, winUI.maxFPS
	locked := winUI.cursorLocked
	remoteCur := winUI.remoteCursor
	hiddenCur := winUI.hiddenCursor
	capSysKeys := winUI.captureSysKeys
	hook, raw := winUI.keyboardHookReady, winUI.rawMouseReady
	autoMouse := winUI.mouseMode != "absolute" && winUI.mouseMode != "relative"
	metricsOn := winUI.showMetrics
	winUI.mu.Unlock()

	if hit.id != barHitNone {
		pressWinControl(surface, hit.id)
	}
	if hit.display != nil {
		if hit.remove {
			confirmWinDisplayRemoval(hwnd, s, *hit.display)
		} else if s != nil && !hit.display.Active {
			selectNativeDisplay(s, hit.display.ID)
		}
		return
	}
	switch hit.id {
	case barHitExtend:
		if s != nil && !s.ViewOnly() && s.displayBusy() == "" && canAddManagedDisplay(tabs) {
			s.pickWindowsExtension(hwnd, hit.rect, tabs)
		}
	case barHitDisplay:
		if s == nil || len(tabs) == 0 {
			return
		}
		menu := make([]winMenuItem, 0, 2*len(tabs)+1)
		if busy := s.displayBusy(); busy != "" {
			menu = append(menu, winMenuItem{Header: true, Label: busy})
		}
		for i, t := range tabs {
			label := t.tooltip()
			if hidden[t.ID] && !t.Active {
				label = Localized("恢复观看 · ", "Resume viewing · ") + label
			}
			menu = append(menu, winMenuItem{Label: label, Checked: t.Active, Cmd: uintptr(i + 1)})
		}
		menu = append(menu, winMenuItem{Header: true, Label: Localized("在新窗口打开", "Open in new window")})
		for i, t := range tabs {
			menu = append(menu, winMenuItem{Label: t.tooltip(), Hint: "↗", Cmd: uintptr(len(tabs) + i + 1)})
		}
		extendChoice := 2*len(tabs) + 1
		if !s.ViewOnly() && s.RemoteOS() == "windows" && s.displayBusy() == "" && canAddManagedDisplay(tabs) {
			menu = append(menu, winMenuItem{Separator: true}, winMenuItem{Label: Localized("添加无线副屏", "Add wireless display"), Hint: "+", Cmd: uintptr(extendChoice)})
		}
		modeChoice := extendChoice + 1
		removeChoice := modeChoice + 1
		stopChoice := removeChoice + 1
		var stopID uint32
		if len(visibleTabs) > 1 {
			for _, tab := range visibleTabs {
				if tab.Active {
					stopID = tab.ID
					break
				}
			}
			if stopID != 0 {
				menu = append(menu, winMenuItem{Label: Localized("停止观看当前屏幕", "Stop viewing active display"), Cmd: uintptr(stopChoice)})
			}
		}
		var modeTarget *DisplayTab
		for i, tab := range tabs {
			if s.ViewOnly() || !tab.Active || !tab.Managed || s.RemoteOS() != "windows" || s.displayBusy() != "" {
				continue
			}
			modeTarget = &tabs[i]
			if len(tab.Modes) > 0 {
				menu = append(menu, winMenuItem{Label: Localized("调整分辨率与刷新率", "Change resolution and refresh rate"), Cmd: uintptr(modeChoice)})
			}
			if len(tabs) > 1 && tab.Virtual && tab.Removable {
				menu = append(menu, winMenuItem{Separator: true}, winMenuItem{Label: Localized("移除当前副屏", "Remove active wireless display"), Danger: true, Cmd: uintptr(removeChoice)})
			}
			break
		}
		// Resolve the choice against the same snapshot even if displays are reordered while the menu is open.
		choice := int(pickWinMenu(hwnd, hit.rect, menu))
		if choice == stopChoice && stopID != 0 {
			stopWinDisplay(s, stopID)
		} else if modeTarget != nil && choice == removeChoice {
			confirmWinDisplayRemoval(hwnd, s, *modeTarget)
		} else if modeTarget != nil && choice == modeChoice {
			changeWinDisplayMode(hwnd, s, hit.rect, *modeTarget)
		} else if choice == extendChoice {
			s.pickWindowsExtension(hwnd, hit.rect, tabs)
		} else if choice > len(tabs) {
			go s.detachWinDisplay(hwnd, tabs[choice-len(tabs)-1].ID)
		} else if choice > 0 {
			restoreWinDisplay(s, tabs[choice-1].ID)
		}
	case barHitTransport:
		showShadcnWinMenu(hwnd, hit.rect, []winMenuItem{
			{Label: Localized("自动 (优先直连)", "Auto (prefer direct)"), Cmd: cmdTransAuto, Checked: tr == "auto"},
			{Label: Localized("TURN 中继 (UDP)", "TURN relay (UDP)"), Cmd: cmdTransTurn, Checked: tr == "turn"},
			{Label: Localized("WS 中转 (单端口)", "WS relay (single port)"), Cmd: cmdTransWS, Checked: tr == "ws-relay"},
		})
	case barHitVideoPrefs:
		if s == nil || s.fixedScreenShare() {
			return
		}
		menu := []winMenuItem{
			{Label: Localized("省流", "Eco"), Cmd: cmdQualEco, Checked: quality == "eco"},
			{Label: Localized("均衡", "Balanced"), Cmd: cmdQualBalanced, Checked: quality == "balanced"},
			{Label: Localized("原画", "Original"), Cmd: cmdQualOriginal, Checked: quality == "original"},
			{Separator: true},
		}
		for _, rate := range []struct {
			value int
			cmd   uintptr
		}{{30, cmdFPS30}, {60, cmdFPS60}, {120, cmdFPS120}, {144, cmdFPS144}} {
			if winFPSAvailable(rate.value, maxFPS) {
				menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d FPS", rate.value), Cmd: rate.cmd, Checked: fps == rate.value})
			}
		}
		showShadcnWinMenu(hwnd, hit.rect, menu)
	case barHitQualEco:
		handleWinCommand(hwnd, cmdQualEco)
	case barHitQualBal:
		handleWinCommand(hwnd, cmdQualBalanced)
	case barHitQualOrg:
		handleWinCommand(hwnd, cmdQualOriginal)
	case barHitFPS30:
		handleWinCommand(hwnd, cmdFPS30)
	case barHitFPS60:
		handleWinCommand(hwnd, cmdFPS60)
	case barHitFPS120:
		handleWinCommand(hwnd, cmdFPS120)
	case barHitFPS144:
		handleWinCommand(hwnd, cmdFPS144)
	case barHitShortcut:
		var shortcutItems = []winMenuItem{{Label: Localized("设备工具", "Device tools"), Header: true}, {Label: Localized("文件管理", "File manager"), Cmd: cmdToolFiles}, {Label: Localized("远程终端", "Remote terminal"), Cmd: cmdToolTerminal}, {Label: Localized("多屏与启动器", "Displays & launcher"), Cmd: cmdToolWorkspace}}
		if len(tabs) > 1 {
			shortcutItems = append(shortcutItems, winMenuItem{Label: Localized("下一显示器", "Next display"), Hint: "Ctrl+Alt+D", Cmd: cmdNextDisplay})
		}
		shortcuts := s.NativeShortcuts()
		if len(shortcuts) > 0 {
			shortcutItems = append(shortcutItems, winMenuItem{Label: Localized("常用快捷键", "Common shortcuts"), Header: true})
			for i, item := range shortcuts {
				shortcutItems = append(shortcutItems, winMenuItem{Label: item.Title, Hint: item.Hint, Cmd: cmdShortcutBase + uintptr(i)})
			}
		}
		viewOnly := s != nil && s.ViewOnly()
		viewLabel := Localized("仅观看", "View only")
		if viewOnly {
			viewLabel = Localized("恢复控制", "Resume control")
		}
		menuItems := append([]winMenuItem{{Label: viewLabel, Hint: "Ctrl+Alt+V", Cmd: cmdViewOnly, Checked: viewOnly}}, shortcutItems...)
		menuItems = append(menuItems, []winMenuItem{
			{Separator: true},
			{Label: Localized("显示与画面", "Display & video"), Header: true},
			{Label: Localized("4:4:4 清晰文字模式", "4:4:4 sharp text"), Cmd: cmdChroma444, Checked: s != nil && s.routed().chroma444.Load()},
			{Label: Localized("远端隐私黑屏", "Blank remote screen"), Cmd: cmdPrivacyBlackout, Checked: s != nil && s.routed().privacyMode.Load()},
			{Label: Localized("性能监控面板", "Performance panel"), Hint: "Ctrl+Shift+I", Cmd: cmdMetricsHUD, Checked: metricsOn},
			{Label: Localized("刷新画面", "Refresh video"), Cmd: cmdRefreshStream},
			{Separator: true},
			{Label: Localized("键鼠与工具", "Input & tools"), Header: true},
			{Label: Localized("自动切换鼠标", "Auto mouse mode"), Hint: "Ctrl+Alt+Shift+L", Cmd: cmdAutoMouse, Checked: autoMouse},
			{Label: Localized("锁定/解锁鼠标", "Lock/unlock pointer"), Hint: "Ctrl+Alt+L", Cmd: cmdToggleLock, Checked: locked},
			{Header: true, Label: Localized("光标", "Cursor")},
			{Label: Localized("本地", "Local"), Cmd: cmdLocalCursor, Checked: !remoteCur && !hiddenCur},
			{Label: Localized("远端", "Remote"), Cmd: cmdRemoteCursor, Checked: remoteCur},
			{Label: Localized("隐藏", "Hidden"), Cmd: cmdHiddenCursor, Checked: hiddenCur},
			{Label: Localized("拦截系统键 (Win / Alt+Tab)", "Capture system keys (Win / Alt+Tab)"), Hint: "Ctrl+Alt+K", Cmd: cmdCaptureSysKeys, Checked: capSysKeys},
			{Label: Localized("Cmd / Ctrl 键互换", "Swap Cmd / Ctrl"), Cmd: cmdCmdCtrlSwap, Checked: s != nil && s.routed().cmdCtrlSwap.Load()},
			{Label: Localized("一键截图 (存至桌面)", "Save screenshot to desktop"), Cmd: cmdScreenshot},
			{Label: Localized("剪贴板同步", "Clipboard sync"), Hint: "›", Cmd: cmdClipboardMode},
			{Label: Localized("同步本地剪贴板", "Sync local clipboard"), Cmd: cmdSyncClip},
			{Separator: true},
			{Label: Localized("远端电源", "Remote power"), Header: true},
			{Label: Localized("远端锁屏", "Lock remote device"), Cmd: cmdPowerLock},
			{Label: Localized("远端睡眠", "Sleep remote device"), Cmd: cmdPowerSleep},
			{Label: Localized("远端重启", "Remote restart"), Cmd: cmdPowerRestart, Danger: true},
			{Label: Localized("远端关机", "Remote shutdown"), Cmd: cmdPowerShutdown, Danger: true},
		}...)
		choice := pickWinMenu(hwnd, hit.rect, availableWinActions(menuItems, winActionAccess{viewOnly: viewOnly, clipboard: s != nil && s.routed().effectiveClipboard() != clipOff, fixedShare: s != nil && s.fixedScreenShare(), keyboardHook: hook, rawMouse: raw}))
		if choice == cmdClipboardMode && s != nil && !s.ViewOnly() {
			mode := s.routed().clipboardMode.Load()
			options := []winMenuItem{{Header: true, Label: Localized("剪贴板同步 · 本次会话", "Clipboard sync · This session")}}
			for i, label := range s.nativeClipboardLabels() {
				options = append(options, winMenuItem{Label: label, Checked: int(mode) == i, Cmd: uintptr(i + 1)})
			}
			s.changeNativeClipboardMode(int(pickWinMenu(hwnd, hit.rect, options)) - 1)
		} else if choice >= cmdShortcutBase && choice < cmdShortcutBase+uintptr(len(shortcuts)) {
			s.SendNativeShortcut(shortcuts[choice-cmdShortcutBase].Combo)
		} else if choice != 0 {
			handleWinCommand(hwnd, choice)
		}
	case barHitResumeControl:
		handleWinCommand(hwnd, cmdViewOnly)
	case barHitClip:
		handleWinCommand(hwnd, cmdToolFiles)
	case barHitAudio:
		handleWinCommand(hwnd, cmdToggleAudio)
	case barHitFullscreen:
		handleWinCommand(hwnd, cmdFullscreen)
	case barHitDisconnect:
		handleWinCommand(hwnd, cmdDisconnect)
	case barHitWinMin:
		procShowWindow.Call(hwnd, 6) // SW_MINIMIZE
	case barHitWinMax:
		if isWinMaximized(hwnd) {
			procShowWindow.Call(hwnd, 9) // SW_RESTORE
		} else {
			procShowWindow.Call(hwnd, 3) // SW_MAXIMIZE
		}
	case barHitWinClose:
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}

func (s *Session) pickWindowsExtension(hwnd uintptr, anchor winRect, tabs []DisplayTab) {
	presets, supported := extensionModeChoices(tabs)
	const defaults, more = 1, 2
	menu := []winMenuItem{{Label: Localized("使用被控端默认设置", "Use host defaults"), Cmd: defaults}}
	for i, m := range presets {
		menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d×%d @ %d Hz", m.Width, m.Height, m.RefreshRate), Cmd: uintptr(i + 3)})
	}
	if len(supported) > 0 {
		menu = append(menu, winMenuItem{Separator: true}, winMenuItem{Label: Localized("更多分辨率…", "More resolutions…"), Cmd: more})
	}
	choice := int(pickWinMenu(hwnd, anchor, menu))
	switch {
	case choice == defaults:
		s.requestWindowsExtension(DisplayMode{})
	case choice == more && len(supported) > 0:
		if mode, ok := pickDisplayMode(hwnd, anchor, supported, nil); ok {
			s.requestWindowsExtension(mode)
		}
	case choice >= 3 && choice-3 < len(presets):
		s.requestWindowsExtension(presets[choice-3])
	}
}

func pickDisplayMode(hwnd uintptr, anchor winRect, modes []DisplayMode, current *DisplayTab) (DisplayMode, bool) {
	if len(modes) == 0 {
		return DisplayMode{}, false
	}
	type resolution struct{ width, height int }
	var resolutions []resolution
	rates := map[resolution][]DisplayMode{}
	for _, mode := range modes {
		size := resolution{mode.Width, mode.Height}
		if len(rates[size]) == 0 {
			resolutions = append(resolutions, size)
		}
		rates[size] = append(rates[size], mode)
	}
	menu := make([]winMenuItem, 0, len(resolutions)+1)
	menu = append(menu, winMenuItem{Header: true, Label: Localized("分辨率", "Resolution")})
	for i, size := range resolutions {
		menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d×%d", size.width, size.height), Cmd: uintptr(i + 1), Checked: current != nil && current.Width == size.width && current.Height == size.height})
	}
	choice := int(pickDisplayModePage(hwnd, anchor, menu))
	if choice <= 0 || choice > len(resolutions) {
		return DisplayMode{}, false
	}
	options := rates[resolutions[choice-1]]
	if len(options) == 1 {
		return options[0], true
	}
	menu = []winMenuItem{{Header: true, Label: Localized("刷新率", "Refresh rate")}}
	for i, mode := range options {
		menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d Hz", mode.RefreshRate), Cmd: uintptr(i + 1), Checked: current != nil && current.Width == mode.Width && current.Height == mode.Height && current.RefreshRate == mode.RefreshRate})
	}
	choice = int(pickDisplayModePage(hwnd, anchor, menu))
	if choice <= 0 || choice > len(options) {
		return DisplayMode{}, false
	}
	return options[choice-1], true
}

func pickDisplayModePage(hwnd uintptr, anchor winRect, items []winMenuItem) uintptr {
	if len(items) < 2 {
		return 0
	}
	const pageSize = 8
	header, options := items[0], items[1:]
	page := 0
	for {
		start, end := page*pageSize, min((page+1)*pageSize, len(options))
		menu := []winMenuItem{header}
		menu = append(menu, options[start:end]...)
		const previous, next = ^uintptr(0) - 1, ^uintptr(0) - 2
		if page > 0 {
			menu = append(menu, winMenuItem{Label: Localized("上一页", "Previous page"), Cmd: previous})
		}
		if end < len(options) {
			menu = append(menu, winMenuItem{Label: Localized("下一页", "Next page"), Cmd: next})
		}
		switch choice := pickWinMenu(hwnd, anchor, menu); choice {
		case previous:
			page--
		case next:
			page++
		default:
			return choice
		}
	}
}

func (s *Session) requestWindowsExtension(m DisplayMode) {
	s.requestDisplayOperation("display.extend", 0, m, refreshWinDisplayUI)
}

func refreshWinDisplayUI() {
	winUI.mu.Lock()
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppUpdateUI, 0, 0)
	}
}

func winDisplayRemovable(id uint32) bool {
	winUI.mu.Lock()
	defer winUI.mu.Unlock()
	return canRemoveManagedDisplay(winUI.displayTabs, id)
}

func confirmWinDisplayRemoval(hwnd uintptr, s *Session, tab DisplayTab) {
	if s == nil || s.displayBusy() != "" || !winDisplayRemovable(tab.ID) {
		return
	}
	title := fmt.Sprintf(Localized("移除 %s？", "Remove %s?"), tab.Name)
	description := Localized("此屏幕上的窗口将移到主屏或另一块可用屏幕。", "Windows on this display will move to the primary or another available display.")
	if showShadcnWinConfirm(hwnd, title, description, Localized("移除副屏", "Remove display")) && winDisplayRemovable(tab.ID) {
		s.requestDisplayOperation("display.remove", tab.ID, DisplayMode{}, refreshWinDisplayUI)
	}
}

func changeWinDisplayMode(hwnd uintptr, s *Session, anchor winRect, tab DisplayTab) {
	if mode, ok := pickDisplayMode(hwnd, anchor, tab.Modes, &tab); ok {
		s.requestDisplayOperation("display.mode", tab.ID, mode, refreshWinDisplayUI)
	}
}

func showWinDisplayContext(hwnd uintptr, x, y int32) {
	winUI.mu.Lock()
	s := winUI.sess
	tabs := winUI.displayTabs
	visible := len(visibleWinDisplays(tabs))
	var hit barItem
	for _, item := range winUI.barItems {
		if item.display != nil && ptInRect(item.rect, x, y) {
			hit = item
			break
		}
	}
	winUI.mu.Unlock()
	if s == nil || hit.display == nil {
		return
	}
	tab := *hit.display
	const open, stop, mode, remove = 1, 2, 3, 4
	items := []winMenuItem{{Header: true, Label: tab.Name}}
	if busy := s.displayBusy(); busy != "" {
		items = append(items, winMenuItem{Header: true, Label: busy})
	}
	if len(tabs) > 1 {
		items = append(items, winMenuItem{Label: Localized("在新窗口打开", "Open in new window"), Cmd: open})
	}
	if visible > 1 {
		items = append(items, winMenuItem{Label: Localized("停止观看此屏幕", "Stop viewing this display"), Cmd: stop})
	}
	if !s.ViewOnly() && s.displayBusy() == "" && tab.Managed && s.RemoteOS() == "windows" {
		if len(tab.Modes) != 0 {
			items = append(items, winMenuItem{Label: Localized("调整分辨率与刷新率", "Change resolution and refresh rate"), Cmd: mode})
		}
		if tab.Virtual && tab.Removable && len(tabs) > 1 {
			items = append(items, winMenuItem{Separator: true}, winMenuItem{Label: Localized("移除副屏", "Remove display"), Danger: true, Cmd: remove})
		}
	}
	if !slices.ContainsFunc(items, func(item winMenuItem) bool { return item.Cmd != 0 }) {
		return
	}
	switch pickWinMenu(hwnd, hit.rect, items) {
	case open:
		go s.detachWinDisplay(hwnd, tab.ID)
	case stop:
		stopWinDisplay(s, tab.ID)
	case mode:
		changeWinDisplayMode(hwnd, s, hit.rect, tab)
	case remove:
		confirmWinDisplayRemoval(hwnd, s, tab)
	}
}
