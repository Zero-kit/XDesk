//go:build windows

package viewer

import (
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
)

func winMetricsWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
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

func paintWinMetricsHUD(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	dpi := winDPI(hwnd)
	sc := func(v int32) int32 { return scaleDPI(v, dpi) }

	bg := rgbColor(24, 24, 27)
	bd := rgbColor(63, 63, 70)
	drawWinRoundBox(hdc, rc, sc(8), bg, bd, true)

	winUI.mu.Lock()
	text := winUI.metricsText
	winUI.mu.Unlock()
	if text == "" {
		text = "等待性能数据…"
	}

	procSetBkMode.Call(hdc, 1)
	font := makeWinFont(sc(11), 500, "Consolas")
	defer procDeleteObject.Call(font)
	oldF, _, _ := procSelectObject.Call(hdc, font)
	defer procSelectObject.Call(hdc, oldF)

	pad := sc(10)
	txtRC := winRect{Left: rc.Left + pad, Top: rc.Top + sc(8), Right: rc.Right - pad, Bottom: rc.Bottom - sc(8)}
	drawWinText(hdc, text, txtRC, rgbColor(244, 244, 245), dtLeft|dtNoPrefix)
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
	w := scaleDPI(310, dpi)
	h := scaleDPI(122, dpi)
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExLayered|wsExTransparent|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(className)),
		0,
		wsPopup,
		0, 0, uintptr(w), uintptr(h),
		ownerHwnd, 0, hInst, 0,
	)
	if hwnd != 0 {
		procSetLayeredWindowAttributes.Call(hwnd, 0, 218, lwaAlpha)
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
	x := rc.Left + scaleDPI(12, dpi)
	y := rc.Top + scaleDPI(12, dpi)
	w := scaleDPI(310, dpi)
	h := scaleDPI(122, dpi)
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
	snap := s.MetricsSnapshot(vw, vh)
	winUI.mu.Lock()
	winUI.metricsText = snap
	winUI.mu.Unlock()
	positionWinMetricsHUD()
	procInvalidateRect.Call(mh, 0, 0)
}
