//go:build windows

package viewer

import (
	"fmt"

	"strings"
	"syscall"
	"time"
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

func scaleDPI(px int32, dpi int32) int32 {
	return (px*dpi + 48) / 96
}

func winToolbarHeight(hwnd uintptr, fullscreen bool) int32 {
	if fullscreen {
		winUI.mu.Lock()
		show := winUI.fsShowBar
		winUI.mu.Unlock()
		if !show {
			return 0
		}
	}
	return scaleDPI(40, winDPI(hwnd))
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

func enableWinDarkMenus() {
	// uxtheme.dll undocumented ordinals on Win10 1903+ / Win11:
	// #135 SetPreferredAppMode(ForceDark=2), #136 FlushMenuThemes()
	if uxthemeDLL.Load() != nil {
		return
	}
	if h := uxthemeDLL.Handle(); h != 0 {
		if p135, err := windows.GetProcAddressByOrdinal(windows.Handle(h), 135); err == nil && p135 != 0 {
			_, _, _ = syscall.SyscallN(p135, 2)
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
	if pal.Dark {
		enableWinDarkMenus()
	}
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
	baseTitle := winUI.baseTitle
	tabs := visibleWinDisplays(winUI.displayTabs)
	allTabs := len(winUI.displayTabs)
	session := winUI.sess
	statusText := winUI.statusText
	statsText := winUI.statsText
	qual := winUI.quality
	fps := winUI.fps
	maxFPS := winUI.maxFPS
	audioOn := winUI.audioOn
	hoverID := winUI.hoverBarID
	iconSm := winUI.iconSm
	r := winUI.renderer
	winUI.mu.Unlock()

	h := winToolbarHeight(hwnd, fs)
	if w <= 0 || h <= 0 {
		syncDisplayTips(hwnd, nil)
		return
	}

	motionFor(hwnd).barHeight = h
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
	cGreenBg := pal.GreenBg
	cGreenBd := pal.GreenBd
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
	maximized := isWinMaximized(hwnd)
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
		rx -= bw
		rc := winRect{Left: rx, Top: pillY, Right: rx + bw, Bottom: pillY + pillH}
		fill := bg
		if hoverID == id {
			fill = hover
		}
		drawWinRoundBox(memDC, pressedWinRect(hwnd, id, rc), rad, winControlColor(hwnd, id, fill), bd, true)
		if bold {
			procSelectObject.Call(memDC, fontSemi)
		} else {
			procSelectObject.Call(memDC, fontReg)
		}
		drawWinText(memDC, label, rc, fg, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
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
		addRightBtn(barHitAudio, Localized("声音", "Audio"), sc(48), cGreenBg, cGreenBg, cGreenBd, cGreen, true)
	} else {
		addRightBtn(barHitAudio, Localized("声音", "Audio"), sc(48), cPillBg, cPillHover, cPillBorder, cTextMuted, false)
	}
	addRightBtn(barHitClip, Localized("文件", "Files"), sc(48), cPillBg, cPillHover, cPillBorder, cTextMain, false)
	addRightBtn(barHitShortcut, Localized("操作 ▾", "Tools ▾"), sc(60), cPillBg, cPillHover, cPillBorder, cTextMain, false)

	// FPS segmented control (hide options above the active display's refresh rate)
	allFpsDefs := []struct {
		id  int
		val int
		lbl string
		w   int32
	}{
		{barHitFPS60, 60, "60", sc(34)},
		{barHitFPS120, 120, "120", sc(38)},
		{barHitFPS144, 144, "144", sc(38)},
	}
	fpsDefs := allFpsDefs[:0]
	var fpsTrackW int32 = sc(6)
	for _, fd := range allFpsDefs {
		if fd.val == 60 || maxFPS <= 0 || fd.val <= maxFPS+5 {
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
		items = append(items, barItem{id: fd.id, rect: rc})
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
	canExtend := session != nil && session.RemoteOS() == "windows"
	canExtend = canExtend && windowsExtensionAvailable(tabs)

	showDisplays := allTabs > 1 || (len(tabs) == 1 && canExtend)
	extra := sc(30)
	if canExtend {
		extra += sc(28)
	}
	if lx+devW < rightBound && (!showDisplays || lx+devW+sc(int32(32*len(tabs)+10))+extra < rightBound) {
		devRect := winRect{Left: lx, Top: 0, Right: lx + devW, Bottom: h}
		drawWinText(memDC, shortName, devRect, cTextMain, dtSingleLine|dtVCenter|dtLeft|dtEndEllipsis|dtNoPrefix)
		lx += devW + sc(10)
	}

	if showDisplays {
		count := int32(len(tabs))
		menuW := sc(24)
		tw := min(sc(82), (rightBound-lx-extra)/count)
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
				} else if hoverID == id {
					fill = cPillHover
				}
				drawWinRoundBox(memDC, pressedWinRect(hwnd, id, rc), sc(4), winControlColor(hwnd, id, fill), 0, false)
				label := fmt.Sprint(i+1) + t.marker()
				if tw >= sc(72) {
					label = Localized("屏幕 ", "Screen ") + label
				}
				drawWinText(memDC, label, rc, winControlColor(hwnd, -id, fg), dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
				items = append(items, barItem{id: id, rect: rc, display: &tabs[i]})
				lx += tw
			}
			if canExtend {
				rc := winRect{Left: lx, Top: pillY + sc(3), Right: lx + sc(28), Bottom: pillY + pillH - sc(3)}
				fill := cTrackBg
				if hoverID == barHitExtend {
					fill = cPillHover
				}
				drawWinRoundBox(memDC, pressedWinRect(hwnd, barHitExtend, rc), sc(4), winControlColor(hwnd, barHitExtend, fill), 0, false)
				drawWinText(memDC, "+", rc, cTextMain, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
				items = append(items, barItem{id: barHitExtend, rect: rc})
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
			items = append(items, barItem{id: barHitDisplay, rect: rc})
			lx = track.Right + sc(8)
		} else if rightBound-lx >= sc(32) {
			rc := winRect{Left: lx, Top: pillY, Right: min(lx+sc(60), rightBound), Bottom: pillY + pillH}
			label := "▾"
			for i, t := range tabs {
				if t.Active {
					label = fmt.Sprint(i+1) + t.marker() + " ▾"
				}
			}
			drawWinRoundBox(memDC, rc, rad, cTrackBg, cPillBorder, true)
			drawWinText(memDC, label, rc, cTextMain, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
			items = append(items, barItem{id: barHitDisplay, rect: rc})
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

		items = append(items, barItem{id: barHitTransport, rect: rc})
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

func handleWinBarClick(hwnd uintptr, x, y int32) {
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
	locked := winUI.cursorLocked
	remoteCur := winUI.remoteCursor
	hiddenCur := winUI.hiddenCursor
	chroma444 := winUI.chroma444
	capSysKeys := winUI.captureSysKeys
	privacyOn := winUI.privacyBlackout
	swapOn := winUI.cmdCtrlSwap
	metricsOn := winUI.showMetrics
	winUI.mu.Unlock()

	if hit.id != barHitNone {
		pressWinControl(hwnd, hit.id)
	}
	if hit.display != nil {
		if s != nil && !hit.display.Active {
			selectNativeDisplay(s, hit.display.ID)
		}
		return
	}
	switch hit.id {
	case barHitExtend:
		if s != nil {
			s.pickWindowsExtension(hwnd, hit.rect, tabs)
		}
	case barHitDisplay:
		if s == nil || len(tabs) == 0 {
			return
		}
		menu := make([]winMenuItem, 0, 2*len(tabs)+1)
		for i, t := range tabs {
			label := t.tooltip()
			if hidden[t.ID] && !t.Active {
				label = Localized("恢复观看 · ", "Resume viewing · ") + label
			}
			menu = append(menu, winMenuItem{Label: label, Hint: fmt.Sprint(i+1) + t.marker(), Checked: t.Active, Cmd: uintptr(i + 1)})
		}
		menu = append(menu, winMenuItem{Header: true, Label: Localized("在新窗口打开", "Open in new window")})
		for i, t := range tabs {
			menu = append(menu, winMenuItem{Label: t.tooltip(), Hint: "↗", Cmd: uintptr(len(tabs) + i + 1)})
		}
		extendChoice := 2*len(tabs) + 1
		if s.RemoteOS() == "windows" && windowsExtensionAvailable(tabs) {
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
			if !tab.Active || !tab.Managed || s.RemoteOS() != "windows" {
				continue
			}
			modeTarget = &tabs[i]
			if len(tab.Modes) > 0 {
				menu = append(menu, winMenuItem{Label: Localized("调整分辨率与刷新率", "Change resolution and refresh rate"), Cmd: uintptr(modeChoice)})
			}
			if len(tabs) > 1 {
				menu = append(menu, winMenuItem{Separator: true}, winMenuItem{Label: Localized("移除当前副屏", "Remove active wireless display"), Danger: true, Cmd: uintptr(removeChoice)})
			}
			break
		}
		// Resolve the choice against the same snapshot even if displays are reordered while the menu is open.
		choice := int(pickWinMenu(hwnd, hit.rect, menu))
		if choice == stopChoice && stopID != 0 {
			stopWinDisplay(s, stopID)
		} else if modeTarget != nil && choice == removeChoice {
			s.sendControlPacket(map[string]any{"type": "display.remove", "display_id": modeTarget.ID})
		} else if modeTarget != nil && choice == modeChoice {
			if mode, ok := pickDisplayMode(hwnd, hit.rect, modeTarget.Modes); ok {
				s.sendControlPacket(map[string]any{"type": "display.mode", "display_id": modeTarget.ID, "width": mode.Width, "height": mode.Height, "refresh_rate": mode.RefreshRate})
			}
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
	case barHitQualEco:
		handleWinCommand(hwnd, cmdQualEco)
	case barHitQualBal:
		handleWinCommand(hwnd, cmdQualBalanced)
	case barHitQualOrg:
		handleWinCommand(hwnd, cmdQualOriginal)
	case barHitFPS60:
		handleWinCommand(hwnd, cmdFPS60)
	case barHitFPS120:
		handleWinCommand(hwnd, cmdFPS120)
	case barHitFPS144:
		handleWinCommand(hwnd, cmdFPS144)
	case barHitShortcut:
		remoteOS := ""
		if s != nil {
			remoteOS = s.RemoteOS()
		}
		var shortcutItems = []winMenuItem{{Label: Localized("设备工具", "Device tools"), Header: true}, {Label: Localized("文件管理", "File manager"), Cmd: cmdToolFiles}, {Label: Localized("远程终端", "Remote terminal"), Cmd: cmdToolTerminal}, {Label: Localized("多屏与启动器", "Displays & launcher"), Cmd: cmdToolWorkspace}}
		if len(tabs) > 1 {
			shortcutItems = append(shortcutItems, winMenuItem{Label: Localized("下一显示器", "Next display"), Hint: "Ctrl+Alt+D", Cmd: cmdNextDisplay})
		}
		shortcutItems = append(shortcutItems, winMenuItem{Label: Localized("常用快捷键", "Common shortcuts"), Header: true})
		switch remoteOS {
		case "darwin":
			shortcutItems = append(shortcutItems,
				winMenuItem{Label: Localized("聚焦搜索", "Spotlight"), Hint: "⌘+Space", Cmd: cmdMacSpotlight},
				winMenuItem{Label: Localized("切换应用", "Switch apps"), Hint: "⌘+Tab", Cmd: cmdMacCmdTab},
				winMenuItem{Label: Localized("强制退出", "Force quit"), Hint: "⌘+⌥+Esc", Cmd: cmdMacForceQuit},
				winMenuItem{Label: Localized("锁定屏幕", "Lock screen"), Hint: "⌃+⌘+Q", Cmd: cmdMacLock},
			)
		case "linux":
			shortcutItems = append(shortcutItems,
				winMenuItem{Label: Localized("显示桌面", "Show desktop"), Hint: "Super+D", Cmd: cmdWinD},
				winMenuItem{Label: Localized("切换窗口", "Switch windows"), Hint: "Alt+Tab", Cmd: cmdAltTab},
				winMenuItem{Label: Localized("打开终端", "Open terminal"), Hint: "Ctrl+Alt+T", Cmd: cmdLinuxTerm},
			)
		default:
			shortcutItems = append(shortcutItems,
				winMenuItem{Label: Localized("发送 Ctrl+Alt+Del", "Send Ctrl+Alt+Del"), Cmd: cmdCAD},
				winMenuItem{Label: Localized("任务管理器", "Task Manager"), Hint: "Ctrl+Shift+Esc", Cmd: cmdCSE},
				winMenuItem{Label: Localized("显示桌面", "Show desktop"), Hint: "Win+D", Cmd: cmdWinD},
				winMenuItem{Label: Localized("切换窗口", "Switch windows"), Hint: "Alt+Tab", Cmd: cmdAltTab},
			)
		}
		menuItems := append(shortcutItems, []winMenuItem{
			{Separator: true},
			{Label: Localized("显示与画面", "Display & video"), Header: true},
			{Label: Localized("4:4:4 清晰文字模式", "4:4:4 sharp text"), Cmd: cmdChroma444, Checked: chroma444},
			{Label: Localized("远端隐私黑屏", "Blank remote screen"), Cmd: cmdPrivacyBlackout, Checked: privacyOn},
			{Label: Localized("性能监控面板", "Performance panel"), Hint: "Ctrl+Shift+I", Cmd: cmdMetricsHUD, Checked: metricsOn},
			{Label: Localized("刷新画面", "Refresh video"), Cmd: cmdRefreshStream},
			{Separator: true},
			{Label: Localized("键鼠与工具", "Input & tools"), Header: true},
			{Label: Localized("锁定/解锁鼠标", "Lock/unlock pointer"), Hint: "Ctrl+Alt+L", Cmd: cmdToggleLock, Checked: locked},
			{Header: true, Label: Localized("光标", "Cursor")},
			{Label: Localized("本地", "Local"), Cmd: cmdLocalCursor, Checked: !remoteCur && !hiddenCur},
			{Label: Localized("远端", "Remote"), Cmd: cmdRemoteCursor, Checked: remoteCur},
			{Label: Localized("隐藏", "Hidden"), Cmd: cmdHiddenCursor, Checked: hiddenCur},
			{Label: Localized("拦截系统键 (Win / Alt+Tab)", "Capture system keys (Win / Alt+Tab)"), Cmd: cmdCaptureSysKeys, Checked: capSysKeys},
			{Label: Localized("Cmd / Ctrl 键互换", "Swap Cmd / Ctrl"), Cmd: cmdCmdCtrlSwap, Checked: swapOn},
			{Label: Localized("一键截图 (存至桌面)", "Save screenshot to desktop"), Cmd: cmdScreenshot},
			{Label: Localized("同步本地剪贴板", "Sync local clipboard"), Cmd: cmdSyncClip},
			{Separator: true},
			{Label: Localized("远端电源", "Remote power"), Header: true},
			{Label: Localized("远端锁屏", "Lock remote device"), Cmd: cmdPowerLock},
			{Label: Localized("远端睡眠", "Sleep remote device"), Cmd: cmdPowerSleep},
			{Label: Localized("远端重启", "Remote restart"), Cmd: cmdPowerRestart, Danger: true},
			{Label: Localized("远端关机", "Remote shutdown"), Cmd: cmdPowerShutdown, Danger: true},
		}...)
		showShadcnWinMenu(hwnd, hit.rect, menuItems)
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
	for _, tab := range tabs {
		if tab.Managed && len(tab.Modes) > 0 {
			mode, ok := pickDisplayMode(hwnd, anchor, tab.Modes)
			if ok {
				s.requestWindowsExtension(mode)
			}
			return
		}
	}
	// A driver cannot advertise modes for a monitor that does not exist yet.
	// Offer a desired initial mode, then display the host's actual selection.
	modes := []DisplayMode{{1920, 1080, 60}, {1920, 1080, 120}, {2560, 1440, 60}, {2560, 1440, 120}, {3840, 2160, 60}}
	menu := []winMenuItem{{Label: Localized("使用被控端默认设置", "Use host defaults"), Cmd: 1}}
	for i, m := range modes {
		menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d×%d @ %d Hz", m.Width, m.Height, m.RefreshRate), Cmd: uintptr(i + 2)})
	}
	choice := int(pickWinMenu(hwnd, anchor, menu))
	if choice == 1 {
		s.requestWindowsExtension(DisplayMode{})
	} else if choice >= 2 && choice <= len(menu) {
		s.requestWindowsExtension(modes[choice-2])
	}
}

func pickDisplayMode(hwnd uintptr, anchor winRect, modes []DisplayMode) (DisplayMode, bool) {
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
		menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d×%d", size.width, size.height), Cmd: uintptr(i + 1)})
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
		menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d Hz", mode.RefreshRate), Cmd: uintptr(i + 1)})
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
	if !s.sendControlPacket(map[string]any{"type": "display.extend", "add_display": true, "width": m.Width, "height": m.Height, "refresh_rate": m.RefreshRate}) {
		s.notifyTransientStatus(Localized("无线副屏请求发送失败，请检查连接", "Could not request a wireless display. Check the connection."), 4*time.Second)
	}
}

func windowsExtensionAvailable(tabs []DisplayTab) bool {
	managed := 0
	for _, tab := range tabs {
		if tab.Managed {
			managed++
		}
	}
	return len(tabs) > 0 && managed < 4
}
