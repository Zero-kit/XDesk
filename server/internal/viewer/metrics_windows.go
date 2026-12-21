//go:build windows

package viewer

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

const (
	wsExLayered     = 0x00080000
	wsExTransparent = 0x00000020
	wsExToolWindow  = 0x00000080
	wsExNoActivate  = 0x08000000
	lwaAlpha        = 0x00000002
)

var (
	procSetLayeredWindowAttributes = user32DLL.NewProc("SetLayeredWindowAttributes")
	winMetricsOnce                 sync.Once
	winMetricsCB                   uintptr
	winMetricsClass                = "XDeskWinMetricsHUD"
	winMetricsMu                   sync.Mutex
	winMetricsSnap                 = ViewerMetrics{FPS: -1, BitrateKbps: -1, RTTMs: -1}
)

func winMetricsWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if handleMotionEvent(hwnd, uintptr(msg), wParam) {
		return 0
	}
	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		paintWinMetricsHUD(hwnd)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func formatMetricsBitrate(kbps int) string {
	if kbps < 0 {
		return "—"
	}
	if kbps >= 1000 {
		return fmt.Sprintf("%.1f Mbps", float64(kbps)/1000.0)
	}
	return fmt.Sprintf("%d kbps", kbps)
}

func paintWinMetricsHUD(hwnd uintptr) {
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
	cAmber := rgbColor(245, 158, 11) // #F59E0B
	if !pal.Dark {
		cAmber = rgbColor(180, 83, 9) // #B45309
	}

	// Card background + 1px border
	bgBrush, _, _ := procCreateSolidBrush.Call(pal.HudBg)
	procFillRect.Call(memDC, uintptr(unsafe.Pointer(&rc)), bgBrush)
	procDeleteObject.Call(bgBrush)
	drawWinRoundBox(memDC, rc, sc(10), pal.HudBg, pal.HudBorder, true)

	winMetricsMu.Lock()
	m := winMetricsSnap
	winMetricsMu.Unlock()

	procSetBkMode.Call(memDC, 1) // TRANSPARENT
	fontTitle := makeWinFont(sc(12), 600, "Microsoft YaHei UI")
	fontLbl := makeWinFont(sc(10), 500, "Microsoft YaHei UI")
	fontVal := makeWinFont(sc(13), 600, "Consolas")
	fontPill := makeWinFont(sc(10), 600, "Consolas")
	defer func() {
		procDeleteObject.Call(fontTitle)
		procDeleteObject.Call(fontLbl)
		procDeleteObject.Call(fontVal)
		procDeleteObject.Call(fontPill)
	}()

	pad := sc(12)
	// --- Header Row (32px) ---
	hdrH := sc(32)
	dotS := sc(7)
	dotX := pad
	dotY := (hdrH - dotS) / 2
	dotColor := pal.Green
	if m.RTTMs < 0 {
		dotColor = pal.TextMuted
	} else if m.RTTMs > 80 {
		dotColor = pal.RedFg
	} else if m.RTTMs > 35 {
		dotColor = cAmber
	}
	dotBrush, _, _ := procCreateSolidBrush.Call(dotColor)
	dotPen, _, _ := procCreatePen.Call(5, 0, 0)
	oldB, _, _ := procSelectObject.Call(memDC, dotBrush)
	oldP, _, _ := procSelectObject.Call(memDC, dotPen)
	procEllipse.Call(memDC, uintptr(dotX), uintptr(dotY), uintptr(dotX+dotS), uintptr(dotY+dotS))
	procSelectObject.Call(memDC, oldB)
	procSelectObject.Call(memDC, oldP)
	procDeleteObject.Call(dotBrush)
	procDeleteObject.Call(dotPen)

	procSelectObject.Call(memDC, fontTitle)
	drawWinText(memDC, Localized("性能监控", "Metrics"), winRect{Left: dotX + dotS + sc(7), Top: 0, Right: sc(120), Bottom: hdrH}, pal.HudText, dtSingleLine|dtVCenter|dtLeft|dtNoPrefix)

	// Right-aligned Codec + Mode badges
	rx := w - pad
	codecStr := m.Codec
	if codecStr == "" {
		codecStr = "—"
	}
	procSelectObject.Call(memDC, fontPill)
	cw := measureWinText(memDC, codecStr) + sc(12)
	if cw < sc(36) {
		cw = sc(36)
	}
	rx -= cw
	codecRC := winRect{Left: rx, Top: sc(7), Right: rx + cw, Bottom: hdrH - sc(7)}
	drawWinRoundBox(memDC, codecRC, sc(4), pal.PillBg, pal.PillBorder, true)
	drawWinText(memDC, codecStr, codecRC, pal.HudText, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)

	modeStr := m.Mode
	if modeStr == "" {
		modeStr = Localized("连接中", "Connecting")
	}
	procSelectObject.Call(memDC, fontLbl)
	mw := measureWinText(memDC, modeStr) + sc(14)
	if mw > sc(110) {
		mw = sc(110)
	}
	rx -= mw + sc(6)
	modeRC := winRect{Left: rx, Top: sc(7), Right: rx + mw, Bottom: hdrH - sc(7)}
	drawWinRoundBox(memDC, modeRC, sc(4), pal.GreenBg, pal.GreenBd, true)
	drawWinText(memDC, modeStr, modeRC, pal.Green, dtSingleLine|dtVCenter|dtCenter|dtEndEllipsis|dtNoPrefix)

	// Header divider
	sepRC := winRect{Left: sc(1), Top: hdrH, Right: w - sc(1), Bottom: hdrH + 1}
	sepB, _, _ := procCreateSolidBrush.Call(pal.Sep)
	procFillRect.Call(memDC, uintptr(unsafe.Pointer(&sepRC)), sepB)
	procDeleteObject.Call(sepB)

	// --- 2x3 Structured Metric Grid ---
	gridTop := hdrH + sc(10)
	colW := (w - pad*2) / 3
	rowH := sc(42)

	fpsVal := "—"
	if m.FPS >= 0 {
		fpsVal = fmt.Sprintf("%d FPS", m.FPS)
	}
	rttVal := "—"
	rttCol := pal.HudText
	if m.RTTMs >= 0 {
		rttVal = fmt.Sprintf("%d ms", m.RTTMs)
		if m.RTTMs <= 35 {
			rttCol = pal.Green
		} else if m.RTTMs <= 80 {
			rttCol = cAmber
		} else {
			rttCol = pal.RedFg
		}
	}
	brVal := formatMetricsBitrate(m.BitrateKbps)
	resVal := "—"
	if m.Width > 0 && m.Height > 0 {
		resVal = fmt.Sprintf("%d×%d", m.Width, m.Height)
	}
	dropVal := fmt.Sprintf("%d", m.Dropped)
	dropCol := pal.HudText
	if m.Dropped > 0 {
		dropCol = pal.RedFg
	}
	audioVal := Localized("静音", "Muted")
	audioCol := pal.TextMuted
	if m.AudioOn {
		audioVal = Localized("开启", "On")
		audioCol = pal.Green
	}

	cells := [6]struct {
		lbl string
		val string
		col uintptr
	}{
		{Localized("实时帧率", "FPS"), fpsVal, pal.HudText},
		{Localized("网络延迟", "Latency"), rttVal, rttCol},
		{Localized("实时码率", "Bitrate"), brVal, pal.HudText},
		{Localized("画面分辨率", "Resolution"), resVal, pal.HudText},
		{Localized("累计丢帧", "Dropped"), dropVal, dropCol},
		{Localized("远端音频", "Remote audio"), audioVal, audioCol},
	}

	for i, c := range cells {
		col := int32(i % 3)
		row := int32(i / 3)
		cx := pad + col*colW
		cy := gridTop + row*rowH
		procSelectObject.Call(memDC, fontLbl)
		drawWinText(memDC, c.lbl, winRect{Left: cx, Top: cy, Right: cx + colW - sc(4), Bottom: cy + sc(14)}, pal.TextMuted, dtSingleLine|dtVCenter|dtLeft|dtNoPrefix)
		procSelectObject.Call(memDC, fontVal)
		drawWinText(memDC, c.val, winRect{Left: cx, Top: cy + sc(15), Right: cx + colW - sc(4), Bottom: cy + sc(35)}, c.col, dtSingleLine|dtVCenter|dtLeft|dtEndEllipsis|dtNoPrefix)
	}

	// --- 30s Live FPS Sparkline Chart ---
	chartTop := gridTop + rowH*2 + sc(4)
	chartRC := winRect{Left: pad, Top: chartTop, Right: w - pad, Bottom: h - sc(10)}
	drawWinRoundBox(memDC, chartRC, sc(6), pal.TrackBg, pal.PillBorder, true)

	procSelectObject.Call(memDC, fontLbl)
	drawWinText(memDC, Localized("FPS 趋势 (30s)", "FPS trend (30s)"), winRect{Left: chartRC.Left + sc(7), Top: chartRC.Top + sc(3), Right: chartRC.Right - sc(60), Bottom: chartRC.Top + sc(16)}, pal.TextMuted, dtSingleLine|dtVCenter|dtLeft|dtNoPrefix)
	if m.FPSCap > 0 {
		capLbl := fmt.Sprintf(Localized("上限 %d", "Limit %d"), m.FPSCap)
		drawWinText(memDC, capLbl, winRect{Left: chartRC.Right - sc(60), Top: chartRC.Top + sc(3), Right: chartRC.Right - sc(7), Bottom: chartRC.Top + sc(16)}, pal.TextMuted, dtSingleLine|dtVCenter|dtLeft|dtNoPrefix)
	}

	if len(m.FPSHistory) >= 2 {
		maxV := 60
		if m.FPSCap > maxV {
			maxV = m.FPSCap
		}
		for _, v := range m.FPSHistory {
			if v > maxV {
				maxV = v
			}
		}
		plotL := chartRC.Left + sc(8)
		plotR := chartRC.Right - sc(8)
		plotT := chartRC.Top + sc(18)
		plotB := chartRC.Bottom - sc(6)
		plotW := plotR - plotL
		plotH := plotB - plotT
		if plotW > 4 && plotH > 4 {
			penW := sc(2)
			if penW < 1 {
				penW = 1
			}
			linePen, _, _ := procCreatePen.Call(0, uintptr(penW), pal.Green)
			oldLP, _, _ := procSelectObject.Call(memDC, linePen)
			n := len(m.FPSHistory)
			for i, v := range m.FPSHistory {
				px := plotL + (plotW*int32(i))/int32(n-1)
				if v < 0 {
					v = 0
				}
				if v > maxV {
					v = maxV
				}
				py := plotB - (plotH*int32(v))/int32(maxV)
				if i == 0 {
					procMoveToEx.Call(memDC, uintptr(px), uintptr(py), 0)
				} else {
					procLineTo.Call(memDC, uintptr(px), uintptr(py))
				}
			}
			procSelectObject.Call(memDC, oldLP)
			procDeleteObject.Call(linePen)
		}
	}

	procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, 0x00CC0020)
}

func ensureWinMetricsHUD(ownerHwnd uintptr) uintptr {
	winUI.mu.Lock()
	existing := winUI.metricsHwnd
	winUI.mu.Unlock()
	if existing != 0 {
		return existing
	}

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className := utf16Ptr(winMetricsClass)
	winMetricsOnce.Do(func() {
		winMetricsCB = syscall.NewCallback(winMetricsWndProc)
		wc := wndClassExW{
			Size:      uint32(unsafe.Sizeof(wndClassExW{})),
			Style:     0x0003,
			WndProc:   winMetricsCB,
			Instance:  hInst,
			ClassName: className,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})

	dpi := winDPI(ownerHwnd)
	w := scaleDPI(326, dpi)
	h := scaleDPI(196, dpi)
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExLayered|wsExTransparent|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(className)),
		0,
		wsPopup,
		0, 0, uintptr(w), uintptr(h),
		ownerHwnd, 0, hInst, 0,
	)
	if hwnd != 0 {
		procSetLayeredWindowAttributes.Call(hwnd, 0, 232, lwaAlpha)
		if procDwmSetWindowAttribute.Find() == nil {
			corner := int32(2) // DWMWCP_ROUND
			procDwmSetWindowAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&corner)), 4)
		}
		winUI.mu.Lock()
		winUI.metricsHwnd = hwnd
		winUI.mu.Unlock()
	}
	return hwnd
}

func positionWinMetricsHUD() {
	winUI.mu.Lock()
	mh := winUI.metricsHwnd
	vh := winUI.videoHwnd
	show := winUI.showMetrics
	winUI.mu.Unlock()
	if mh == 0 || vh == 0 {
		return
	}
	if !show {
		procShowWindow.Call(mh, 0) // SW_HIDE
		return
	}
	var rc winRect
	procGetWindowRect.Call(vh, uintptr(unsafe.Pointer(&rc)))
	dpi := winDPI(vh)
	x := rc.Left + scaleDPI(14, dpi)
	y := rc.Top + scaleDPI(14, dpi)
	w := scaleDPI(326, dpi)
	h := scaleDPI(196, dpi)
	procSetWindowPos.Call(mh, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0x0010|0x0040) // SWP_NOACTIVATE|SWP_SHOWWINDOW
}

func updateWinMetricsHUD() {
	winUI.mu.Lock()
	show := winUI.showMetrics
	mh := winUI.metricsHwnd
	s := winUI.sess
	r := winUI.renderer
	winUI.mu.Unlock()
	if !show || mh == 0 || s == nil {
		return
	}
	var vw, vh int
	if r != nil {
		vw = int(r.videoW.Load())
		vh = int(r.videoH.Load())
	}
	data := s.MetricsData(vw, vh)
	winMetricsMu.Lock()
	winMetricsSnap = data
	winMetricsMu.Unlock()
	positionWinMetricsHUD()
	procInvalidateRect.Call(mh, 0, 0)
}
