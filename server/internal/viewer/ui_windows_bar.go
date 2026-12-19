//go:build windows

package viewer

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dwmapiDLL                      = windows.NewLazySystemDLL("dwmapi.dll")
	gdi32DLL                       = windows.NewLazySystemDLL("gdi32.dll")
	uxthemeDLL                     = windows.NewLazySystemDLL("uxtheme.dll")
	procDwmSetWindowAttribute      = dwmapiDLL.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrameIntoClient   = dwmapiDLL.NewProc("DwmExtendFrameIntoClientArea")

	procBeginPaint        = user32DLL.NewProc("BeginPaint")
	procEndPaint          = user32DLL.NewProc("EndPaint")
	procInvalidateRect    = user32DLL.NewProc("InvalidateRect")
	procFillRect          = user32DLL.NewProc("FillRect")
	procDrawTextW         = user32DLL.NewProc("DrawTextW")
	procTrackPopupMenu    = user32DLL.NewProc("TrackPopupMenu")
	procDestroyMenu       = user32DLL.NewProc("DestroyMenu")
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

	htClient      = 1
	htCaption     = 2
	htTop         = 12
	htTopLeft     = 13
	htTopRight    = 14

	dtSingleLine  = 0x00000020
	dtVCenter     = 0x00000004
	dtCenter      = 0x00000001
	dtLeft        = 0x00000000
	dtEndEllipsis = 0x00008000
	dtNoPrefix    = 0x00000800

	tpmLeftAlign   = 0x0000
	tpmTopAlign    = 0x0000
	tpmReturnCmd   = 0x0100
	tpmRightButton = 0x0002

	barHitNone = iota
	barHitDisplay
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
	id   int
	rect winRect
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
	enableWinDarkMenus()
	if procDwmSetWindowAttribute.Find() == nil {
		dark := int32(1)
		r, _, _ := procDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
		if r != 0 {
			procDwmSetWindowAttribute.Call(hwnd, 19, uintptr(unsafe.Pointer(&dark)), 4)
		}
		// Win11 native rounded corners (DWMWCP_ROUND = 2) + matching dark border/caption color.
		corner := int32(2)
		procDwmSetWindowAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&corner)), 4)
		borderCol := uint32(rgbColor(42, 42, 46))
		procDwmSetWindowAttribute.Call(hwnd, 34, uintptr(unsafe.Pointer(&borderCol)), 4)
		captionCol := uint32(rgbColor(24, 24, 27))
		procDwmSetWindowAttribute.Call(hwnd, 35, uintptr(unsafe.Pointer(&captionCol)), 4)
	}
	// Extend 1px top DWM frame so borderless custom titlebar keeps native drop shadow.
	if procDwmExtendFrameIntoClient.Find() == nil {
		margins := dwmMargins{Top: 1}
		procDwmExtendFrameIntoClient.Call(hwnd, uintptr(unsafe.Pointer(&margins)))
	}
}

func drawWinCaptionButton(hdc uintptr, rc winRect, id int, hoverID int, maximized bool, sc func(int32) int32) {
	var bg uintptr
	hasBg := false
	fg := rgbColor(212, 212, 216) // #D4D4D8
	if hoverID == id {
		hasBg = true
		if id == barHitWinClose {
			bg = rgbColor(232, 17, 35) // #E81123 Windows close red
			fg = rgbColor(255, 255, 255)
		} else {
			bg = rgbColor(46, 46, 52) // #2E2E34
			fg = rgbColor(250, 250, 250)
		}
	}
	if hasBg {
		b, _, _ := procCreateSolidBrush.Call(bg)
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), b)
		procDeleteObject.Call(b)
	}

	cx := (rc.Left + rc.Right) / 2
	cy := (rc.Top + rc.Bottom) / 2
	s := sc(5) // half-size of 10px icon
	penW := sc(1)
	if penW < 1 {
		penW = 1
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
	procSetTextColor.Call(hdc, color)
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&rc)), flags)
}

func drawWinRoundBox(hdc uintptr, rc winRect, radius int32, fillColor uintptr, borderColor uintptr, hasBorder bool) {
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
	dispName := winUI.displayName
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

	// Palette (matches macOS ui_darwin.m & Web dark zinc theme)
	cBarBg := rgbColor(24, 24, 27)        // #18181B
	cSep := rgbColor(42, 42, 46)          // #2A2A2E
	cPillBg := rgbColor(39, 39, 42)       // #27272A
	cPillHover := rgbColor(52, 52, 58)    // #34343A
	cPillBorder := rgbColor(63, 63, 70)   // #3F3F46
	cTrackBg := rgbColor(36, 36, 40)      // #242428
	cActiveBg := rgbColor(250, 250, 250)  // #FAFAFA
	cActiveFg := rgbColor(9, 9, 11)       // #09090B
	cTextMain := rgbColor(244, 244, 245)  // #F4F4F5
	cTextMuted := rgbColor(161, 161, 170) // #A1A1AA
	cGreen := rgbColor(16, 185, 129)      // #10B981
	cGreenBg := rgbColor(16, 56, 44)      // emerald tint
	cGreenBd := rgbColor(20, 120, 88)
	cRedBg := rgbColor(64, 24, 26)
	cRedHover := rgbColor(84, 28, 30)
	cRedBd := rgbColor(153, 45, 45)
	cRedFg := rgbColor(252, 165, 165) // #FCA5A5
	cGrayDot := rgbColor(113, 113, 122)

	barRect := winRect{Left: 0, Top: 0, Right: w, Bottom: h}
	bgBrush, _, _ := procCreateSolidBrush.Call(cBarBg)
	procFillRect.Call(memDC, uintptr(unsafe.Pointer(&barRect)), bgBrush)
	procDeleteObject.Call(bgBrush)

	sepRect := winRect{Left: 0, Top: h - 1, Right: w, Bottom: h}
	sepBrush, _, _ := procCreateSolidBrush.Call(cSep)
	procFillRect.Call(memDC, uintptr(unsafe.Pointer(&sepRect)), sepBrush)
	procDeleteObject.Call(sepBrush)

	procSetBkMode.Call(memDC, 1) // TRANSPARENT

	fontSemi := makeWinFont(sc(12), 600, "Microsoft YaHei UI")
	fontReg := makeWinFont(sc(11), 500, "Microsoft YaHei UI")
	fontMono := makeWinFont(sc(11), 500, "Consolas")
	defer func() {
		procDeleteObject.Call(fontSemi)
		procDeleteObject.Call(fontReg)
		procDeleteObject.Call(fontMono)
	}()

	items := make([]barItem, 0, 17)
	pillY := (h - sc(26)) / 2
	pillH := sc(26)
	rad := sc(6)

	// --- Native Windows caption buttons on far right (minimize / maximize / close) ---
	capW := sc(42)
	capH := h - 1
	maximized := isWinMaximized(hwnd)
	rx := w
	for _, cid := range []int{barHitWinClose, barHitWinMax, barHitWinMin} {
		rx -= capW
		rc := winRect{Left: rx, Top: 0, Right: rx + capW, Bottom: capH}
		drawWinCaptionButton(memDC, rc, cid, hoverID, maximized, sc)
		items = append(items, barItem{id: cid, rect: rc})
	}
	// Subtle vertical divider between XDesk controls and native window buttons
	rx -= sc(6)
	divRC := winRect{Left: rx, Top: pillY + sc(4), Right: rx + 1, Bottom: pillY + pillH - sc(4)}
	divBrush, _, _ := procCreateSolidBrush.Call(cSep)
	procFillRect.Call(memDC, uintptr(unsafe.Pointer(&divRC)), divBrush)
	procDeleteObject.Call(divBrush)
	rx -= sc(10)

	// --- Right group layout (right-to-left) ---
	addRightBtn := func(id int, label string, bw int32, bg, hover, bd, fg uintptr, bold bool) {
		rx -= bw
		rc := winRect{Left: rx, Top: pillY, Right: rx + bw, Bottom: pillY + pillH}
		fill := bg
		if hoverID == id {
			fill = hover
		}
		drawWinRoundBox(memDC, rc, rad, fill, bd, true)
		if bold {
			procSelectObject.Call(memDC, fontSemi)
		} else {
			procSelectObject.Call(memDC, fontReg)
		}
		drawWinText(memDC, label, rc, fg, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
		items = append(items, barItem{id: id, rect: rc})
		rx -= sc(6)
	}

	addRightBtn(barHitDisconnect, "断开", sc(46), cRedBg, cRedHover, cRedBd, cRedFg, false)
	addRightBtn(barHitFullscreen, "全屏", sc(46), cPillBg, cPillHover, cPillBorder, cTextMain, false)
	if audioOn {
		addRightBtn(barHitAudio, "声音", sc(48), cGreenBg, cGreenBg, cGreenBd, cGreen, true)
	} else {
		addRightBtn(barHitAudio, "声音", sc(48), cPillBg, cPillHover, cPillBorder, cTextMuted, false)
	}
	addRightBtn(barHitClip, "文件", sc(48), cPillBg, cPillHover, cPillBorder, cTextMain, false)
	addRightBtn(barHitShortcut, "操作 ▾", sc(60), cPillBg, cPillHover, cPillBorder, cTextMain, false)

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
		if active {
			drawWinRoundBox(memDC, rc, sc(4), cActiveBg, 0, false)
			procSelectObject.Call(memDC, fontSemi)
			drawWinText(memDC, fd.lbl, rc, cActiveFg, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
		} else {
			if hoverID == fd.id {
				drawWinRoundBox(memDC, rc, sc(4), cPillHover, 0, false)
			}
			procSelectObject.Call(memDC, fontReg)
			drawWinText(memDC, fd.lbl, rc, cTextMuted, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
		}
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
		{barHitQualEco, "eco", "省流"},
		{barHitQualBal, "balanced", "均衡"},
		{barHitQualOrg, "original", "原画"},
	}
	qx := qualTrack.Left + sc(3)
	qw := sc(42)
	for _, qd := range qualDefs {
		rc := winRect{Left: qx, Top: pillY + sc(3), Right: qx + qw, Bottom: pillY + pillH - sc(3)}
		active := qual == qd.key
		if active {
			drawWinRoundBox(memDC, rc, sc(4), cActiveBg, 0, false)
			procSelectObject.Call(memDC, fontSemi)
			drawWinText(memDC, qd.lbl, rc, cActiveFg, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
		} else {
			if hoverID == qd.id {
				drawWinRoundBox(memDC, rc, sc(4), cPillHover, 0, false)
			}
			procSelectObject.Call(memDC, fontReg)
			drawWinText(memDC, qd.lbl, rc, cTextMuted, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)
		}
		items = append(items, barItem{id: qd.id, rect: rc})
		qx += qw
	}
	rightBound := rx - sc(12)

	// --- Left group layout ---
	lx := sc(12)
	if iconSm != 0 {
		iconS := sc(16)
		iconY := (h - iconS) / 2
		procDrawIconEx.Call(memDC, uintptr(lx), uintptr(iconY), iconSm, uintptr(iconS), uintptr(iconS), 0, 0, 0x0003) // DI_NORMAL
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
	if lx+devW < rightBound {
		devRect := winRect{Left: lx, Top: 0, Right: lx + devW, Bottom: h}
		drawWinText(memDC, shortName, devRect, cTextMain, dtSingleLine|dtVCenter|dtLeft|dtEndEllipsis|dtNoPrefix)
		lx += devW + sc(10)
	}

	// Display switcher pill
	dispLabel := dispName
	if dispLabel == "" {
		dispLabel = "主显示器"
	}
	procSelectObject.Call(memDC, fontReg)
	dispW := measureWinText(memDC, dispLabel) + sc(18)
	if dispW < sc(64) {
		dispW = sc(64)
	}
	if dispW > sc(110) {
		dispW = sc(110)
	}
	if lx+dispW < rightBound {
		rc := winRect{Left: lx, Top: pillY, Right: lx + dispW, Bottom: pillY + pillH}
		fill := cPillBg
		if hoverID == barHitDisplay {
			fill = cPillHover
		}
		drawWinRoundBox(memDC, rc, rad, fill, cPillBorder, true)
		drawWinText(memDC, dispLabel, winRect{Left: rc.Left + sc(6), Top: rc.Top, Right: rc.Right - sc(6), Bottom: rc.Bottom}, cTextMain, dtSingleLine|dtVCenter|dtCenter|dtEndEllipsis|dtNoPrefix)
		items = append(items, barItem{id: barHitDisplay, rect: rc})
		lx += dispW + sc(8)
	}

	// Status & transport capsule (content-fitted, never stretches over empty space)
	hudStr := "连接中..."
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
	procSelectObject.Call(memDC, fontMono)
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
		drawWinRoundBox(memDC, rc, rad, fill, cPillBorder, true)

		// Status dot
		dotCol := cGrayDot
		if connected {
			dotCol = cGreen
		}
		dotBrush, _, _ := procCreateSolidBrush.Call(dotCol)
		dotPen, _, _ := procCreatePen.Call(5, 0, 0)
		oldB, _, _ := procSelectObject.Call(memDC, dotBrush)
		oldP, _, _ := procSelectObject.Call(memDC, dotPen)
		dotS := sc(7)
		dotX := rc.Left + sc(9)
		dotY := rc.Top + (pillH-dotS)/2
		procEllipse.Call(memDC, uintptr(dotX), uintptr(dotY), uintptr(dotX+dotS), uintptr(dotY+dotS))
		procSelectObject.Call(memDC, oldB)
		procSelectObject.Call(memDC, oldP)
		procDeleteObject.Call(dotBrush)
		procDeleteObject.Call(dotPen)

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

	procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, 0x00CC0020) // SRCCOPY
}

func showWinPopupMenu(hwnd uintptr, anchor winRect, build func(menu uintptr)) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	build(menu)

	pt := winPoint{X: anchor.Left, Y: anchor.Bottom + 2}
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmLeftAlign|tpmTopAlign|tpmReturnCmd|tpmRightButton, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	if cmd != 0 {
		handleWinCommand(hwnd, cmd)
	}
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
	tr := winUI.transport
	locked := winUI.cursorLocked
	remoteCur := winUI.remoteCursor
	chroma444 := winUI.chroma444
	capSysKeys := winUI.captureSysKeys
	privacyOn := winUI.privacyBlackout
	swapOn := winUI.cmdCtrlSwap
	metricsOn := winUI.showMetrics
	winUI.mu.Unlock()

	switch hit.id {
	case barHitDisplay:
		handleWinCommand(hwnd, cmdNextDisplay)
	case barHitTransport:
		showWinPopupMenu(hwnd, hit.rect, func(menu uintptr) {
			procAppendMenuW.Call(menu, mfString, cmdTransAuto, uintptr(unsafe.Pointer(utf16Ptr("自动 (优先直连)"))))
			procAppendMenuW.Call(menu, mfString, cmdTransTurn, uintptr(unsafe.Pointer(utf16Ptr("TURN 中继 (UDP)"))))
			procAppendMenuW.Call(menu, mfString, cmdTransWS, uintptr(unsafe.Pointer(utf16Ptr("WS 中转 (单端口)"))))
			checkMenu(menu, cmdTransAuto, tr == "auto")
			checkMenu(menu, cmdTransTurn, tr == "turn")
			checkMenu(menu, cmdTransWS, tr == "ws-relay")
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
		showWinPopupMenu(hwnd, hit.rect, func(menu uintptr) {
			procAppendMenuW.Call(menu, mfString, cmdCAD, uintptr(unsafe.Pointer(utf16Ptr("发送 Ctrl+Alt+Del"))))
			procAppendMenuW.Call(menu, mfString, cmdCSE, uintptr(unsafe.Pointer(utf16Ptr("发送 Ctrl+Shift+Esc (任务管理器)"))))
			procAppendMenuW.Call(menu, mfString, cmdWinD, uintptr(unsafe.Pointer(utf16Ptr("发送 Win+D (显示桌面)"))))
			procAppendMenuW.Call(menu, mfString, cmdAltTab, uintptr(unsafe.Pointer(utf16Ptr("发送 Alt+Tab (切换窗口)"))))
			procAppendMenuW.Call(menu, mfSeparator, 0, 0)
			procAppendMenuW.Call(menu, mfString, cmdToggleLock, uintptr(unsafe.Pointer(utf16Ptr("锁定/解锁鼠标 (Ctrl+Alt+L)"))))
			checkMenu(menu, cmdToggleLock, locked)
			procAppendMenuW.Call(menu, mfString, cmdRemoteCursor, uintptr(unsafe.Pointer(utf16Ptr("远端光标模式 (防双鼠标)"))))
			checkMenu(menu, cmdRemoteCursor, remoteCur)
			procAppendMenuW.Call(menu, mfString, cmdChroma444, uintptr(unsafe.Pointer(utf16Ptr("4:4:4 清晰文字模式"))))
			checkMenu(menu, cmdChroma444, chroma444)
			procAppendMenuW.Call(menu, mfString, cmdCaptureSysKeys, uintptr(unsafe.Pointer(utf16Ptr("拦截系统键 (Win / Alt+Tab)"))))
			checkMenu(menu, cmdCaptureSysKeys, capSysKeys)
			procAppendMenuW.Call(menu, mfString, cmdPrivacyBlackout, uintptr(unsafe.Pointer(utf16Ptr("远端隐私黑屏"))))
			checkMenu(menu, cmdPrivacyBlackout, privacyOn)
			procAppendMenuW.Call(menu, mfString, cmdCmdCtrlSwap, uintptr(unsafe.Pointer(utf16Ptr("Cmd / Ctrl 键互换"))))
			checkMenu(menu, cmdCmdCtrlSwap, swapOn)
			procAppendMenuW.Call(menu, mfString, cmdMetricsHUD, uintptr(unsafe.Pointer(utf16Ptr("性能监控面板 (Ctrl+Shift+I)"))))
			checkMenu(menu, cmdMetricsHUD, metricsOn)
			procAppendMenuW.Call(menu, mfSeparator, 0, 0)
			procAppendMenuW.Call(menu, mfString, cmdMatchRes, uintptr(unsafe.Pointer(utf16Ptr("匹配本地分辨率"))))
			procAppendMenuW.Call(menu, mfString, cmdRestoreRes, uintptr(unsafe.Pointer(utf16Ptr("恢复远端分辨率"))))
			procAppendMenuW.Call(menu, mfString, cmdScreenshot, uintptr(unsafe.Pointer(utf16Ptr("一键截图 (存至桌面并复制)"))))
			procAppendMenuW.Call(menu, mfString, cmdSendFile, uintptr(unsafe.Pointer(utf16Ptr("文件传输…"))))
			procAppendMenuW.Call(menu, mfString, cmdSyncClip, uintptr(unsafe.Pointer(utf16Ptr("同步本地剪贴板"))))
			procAppendMenuW.Call(menu, mfString, cmdRefreshStream, uintptr(unsafe.Pointer(utf16Ptr("刷新画面"))))
			procAppendMenuW.Call(menu, mfSeparator, 0, 0)
			procAppendMenuW.Call(menu, mfString, cmdPowerLock, uintptr(unsafe.Pointer(utf16Ptr("远端锁屏"))))
			procAppendMenuW.Call(menu, mfString, cmdPowerSleep, uintptr(unsafe.Pointer(utf16Ptr("远端睡眠"))))
			procAppendMenuW.Call(menu, mfString, cmdPowerRestart, uintptr(unsafe.Pointer(utf16Ptr("远端重启"))))
			procAppendMenuW.Call(menu, mfString, cmdPowerShutdown, uintptr(unsafe.Pointer(utf16Ptr("远端关机"))))
		})
	case barHitClip:
		handleWinCommand(hwnd, cmdSendFile)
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
