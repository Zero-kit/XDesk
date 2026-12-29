//go:build windows

package viewer

import (
	"fmt"
	"strings"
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
		paintWinPopup(hwnd, drawWinMetricsHUD)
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

func formatStageLatencyLine(m ViewerMetrics) string {
	if m.HostEncodeP50Ms <= 0 && m.DecodePresentP50Ms <= 0 {
		return ""
	}
	var parts []string
	if m.HostEncodeP50Ms > 0 {
		parts = append(parts, fmt.Sprintf(Localized("编码 %.1fms", "Enc %.1fms"), m.HostEncodeP50Ms))
	}
	if m.DecodePresentP50Ms > 0 {
		parts = append(parts, fmt.Sprintf(Localized("解码 %.1fms", "Dec %.1fms"), m.DecodePresentP50Ms))
	}
	if m.FreezeCount > 0 {
		parts = append(parts, fmt.Sprintf(Localized("卡顿 %d", "Freeze %d"), m.FreezeCount))
	}
	return strings.Join(parts, " · ")
}

func drawWinMetricsHUD(hwnd, memDC uintptr, rc winRect, dpi int32) {
	w, h := rc.Right-rc.Left, rc.Bottom-rc.Top
	sc := func(v int32) int32 { return scaleDPI(v, dpi) }
	pal := winPalette(true)
	cAmber := rgbColor(245, 158, 11) // #F59E0B

	// Card background + 1px border
	if !beginWinChrome(memDC, rc, pal.BarBg) {
		fillWinChromeRect(memDC, rc, pal.BarBg)
	}
	drawWinRoundBox(memDC, rc, sc(10), pal.BarBg, pal.PillBorder, true)

	winMetricsMu.Lock()
	m := winMetricsSnap
	winMetricsMu.Unlock()

	procSetBkMode.Call(memDC, 1) // TRANSPARENT
	fontTitle := makeWinFont(sc(13), 700, "Microsoft YaHei UI")
	fontLbl := makeWinFont(sc(12), 400, "Microsoft YaHei UI")
	fontVal := makeWinFont(sc(13), 700, "Consolas")
	fontPill := makeWinFont(sc(12), 700, "Consolas")
	oldFont, _, _ := procSelectObject.Call(memDC, fontTitle)
	defer func() {
		procSelectObject.Call(memDC, oldFont)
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
	fillWinChromeDot(memDC, dotX, dotY, dotS, dotColor)

	title := Localized("性能监控", "Metrics")
	titleX := dotX + dotS + sc(7)
	titleRight := titleX + measureWinText(memDC, title) + sc(2)
	drawWinText(memDC, title, winRect{Left: titleX, Right: titleRight, Bottom: hdrH}, pal.TextMain, dtSingleLine|dtVCenter|dtLeft|dtNoPrefix)

	// Reserve the measured title before placing either right-aligned badge.
	codecStr, modeStr := m.Codec, m.Mode
	if codecStr == "" {
		codecStr = "—"
	}
	if modeStr == "" {
		modeStr = Localized("连接中", "Connecting")
	}
	procSelectObject.Call(memDC, fontLbl)
	modeWidth := measureWinText(memDC, modeStr) + sc(14)
	procSelectObject.Call(memDC, fontPill)
	codecWidth := measureWinText(memDC, codecStr) + sc(12)
	mw, cw := winMetricsBadgeWidths(w, titleRight, modeWidth, codecWidth, dpi)
	badge := func(right, width int32, text string) {
		rc := winRect{Left: right - width, Top: sc(7), Right: right, Bottom: hdrH - sc(7)}
		drawWinRoundBox(memDC, rc, sc(4), pal.PillBg, pal.PillBorder, true)
		rc.Left += sc(4)
		rc.Right -= sc(4)
		drawWinText(memDC, text, rc, pal.TextMain, dtSingleLine|dtVCenter|dtCenter|dtEndEllipsis|dtNoPrefix)
	}
	badge(w-pad, cw, codecStr)
	procSelectObject.Call(memDC, fontLbl)
	badge(w-pad-cw-sc(6), mw, modeStr)

	// Header divider
	sepRC := winRect{Left: sc(1), Top: hdrH, Right: w - sc(1), Bottom: hdrH + 1}
	fillWinChromeRect(memDC, sepRC, pal.Sep)

	// --- 3x3 Structured Metric Grid ---
	gridTop := hdrH + sc(10)
	colW := (w - pad*2) / 3
	rowH := sc(42)

	fpsVal := "—"
	if m.FPS >= 0 {
		fpsVal = fmt.Sprintf("%d FPS", m.FPS)
	}
	rttVal := "—"
	rttCol := pal.TextMain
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
	dropCol := pal.TextMain
	if m.Dropped > 0 {
		dropCol = pal.RedFg
	}
	audioVal := Localized("静音", "Muted")
	audioCol := pal.TextMuted
	if m.AudioOn {
		audioVal = Localized("开启", "On")
		audioCol = pal.Green
	}

	configuredRate := func(kbps int) string {
		if kbps <= 0 {
			return "—"
		}
		return formatMetricsBitrate(kbps)
	}
	cells := [...]struct {
		lbl string
		val string
		col uintptr
	}{
		{Localized("实时帧率", "FPS"), fpsVal, pal.TextMain},
		{Localized("网络延迟", "Latency"), rttVal, rttCol},
		{Localized("视频接收", "Video RX"), brVal, pal.TextMain},
		{Localized("画面分辨率", "Resolution"), resVal, pal.TextMain},
		{Localized("累计丢帧", "Dropped"), dropVal, dropCol},
		{Localized("远端音频", "Remote audio"), audioVal, audioCol},
		{Localized("视频目标", "Target"), configuredRate(m.TargetKbps), pal.TextMain},
		{Localized("编码设置", "Encoder"), configuredRate(m.EncoderKbps), pal.TextMain},
		{Localized("主机发送", "Host TX"), formatMetricsBitrate(m.VideoSendKbps), pal.TextMain},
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
	chartTop := gridTop + rowH*3 + sc(4)
	if m.FallbackReason != "" {
		procSelectObject.Call(memDC, fontLbl)
		drawWinText(memDC, m.FallbackReason, winRect{Left: pad, Top: chartTop - sc(2), Right: w - pad, Bottom: chartTop + sc(12)}, pal.TextMuted, dtSingleLine|dtVCenter|dtLeft|dtEndEllipsis|dtNoPrefix)
		chartTop += sc(16)
	}
	stageLine := formatStageLatencyLine(m)
	chartBottom := h - sc(10)
	if stageLine != "" {
		chartBottom -= sc(18)
	}
	chartRC := winRect{Left: pad, Top: chartTop, Right: w - pad, Bottom: chartBottom}
	drawWinRoundBox(memDC, chartRC, sc(6), pal.TrackBg, pal.PillBorder, true)

	procSelectObject.Call(memDC, fontLbl)
	drawWinText(memDC, fmt.Sprintf(Localized("FPS (30s) · 接收 %.1f MiB", "FPS (30s) · RX %.1f MiB"), float64(m.MediaBytes)/(1<<20)), winRect{Left: chartRC.Left + sc(7), Top: chartRC.Top + sc(3), Right: chartRC.Right - sc(60), Bottom: chartRC.Top + sc(16)}, pal.TextMuted, dtSingleLine|dtVCenter|dtLeft|dtNoPrefix)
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
			var previous winPoint
			n := len(m.FPSHistory)
			for i, v := range m.FPSHistory {
				point := winPoint{plotL + (plotW*int32(i))/int32(n-1), plotB - (plotH*int32(min(max(v, 0), maxV)))/int32(maxV)}
				if i > 0 {
					strokeWinChromeLine(memDC, previous, point, penW, pal.Green)
				}
				previous = point
			}
		}
	}

	if stageLine != "" {
		procSelectObject.Call(memDC, fontLbl)
		drawWinText(memDC, stageLine, winRect{Left: pad, Top: chartBottom + sc(4), Right: w - pad, Bottom: h - sc(6)}, pal.TextMuted, dtSingleLine|dtVCenter|dtLeft|dtEndEllipsis|dtNoPrefix)
	}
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
	h := scaleDPI(284, dpi)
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
	revealed := winUI.fsBarHwnd != 0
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
	y := rc.Top + scaleDPI(14, dpi) + winToolbarLayout(true, revealed, dpi).barHeight
	w := scaleDPI(326, dpi)
	winMetricsMu.Lock()
	snap := winMetricsSnap
	winMetricsMu.Unlock()
	h := scaleDPI(284, dpi)
	if snap.FallbackReason != "" {
		h += scaleDPI(16, dpi)
	}
	if formatStageLatencyLine(snap) != "" {
		h += scaleDPI(18, dpi)
	}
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
	active := s.routed()
	data := active.MetricsData(vw, vh)
	data.Codec = active.presentedCodecLabel(data.Codec)
	winMetricsMu.Lock()
	winMetricsSnap = data
	winMetricsMu.Unlock()
	positionWinMetricsHUD()
	procInvalidateRect.Call(mh, 0, 0)
}
