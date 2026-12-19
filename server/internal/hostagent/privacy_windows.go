//go:build windows

package hostagent

import (
	"log"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var (
	privacyMu       sync.Mutex
	privacyActive   bool
	privacyOverlays []uintptr
	privacyDoneCh   chan struct{}
	privacyClassReg sync.Once
	privacyWndCB    uintptr
	privacyMonCB    uintptr
	privacyKBHookCB uintptr
	privacyMSHookCB uintptr

	privacyUser32             = syscall.NewLazyDLL("user32.dll")
	privacyKernel32           = syscall.NewLazyDLL("kernel32.dll")
	privacyGdi32              = syscall.NewLazyDLL("gdi32.dll")
	procPrivacyGetModule      = privacyKernel32.NewProc("GetModuleHandleW")
	procPrivacyRegisterClass  = privacyUser32.NewProc("RegisterClassExW")
	procPrivacyCreateWindow   = privacyUser32.NewProc("CreateWindowExW")
	procPrivacyDestroyWindow  = privacyUser32.NewProc("DestroyWindow")
	procPrivacyDefWindowProc  = privacyUser32.NewProc("DefWindowProcW")
	procPrivacyGetMessage     = privacyUser32.NewProc("GetMessageW")
	procPrivacyTranslateMsg   = privacyUser32.NewProc("TranslateMessage")
	procPrivacyDispatchMsg    = privacyUser32.NewProc("DispatchMessageW")
	procPrivacyPostMessage    = privacyUser32.NewProc("PostMessageW")
	procPrivacyPostQuit       = privacyUser32.NewProc("PostQuitMessage")
	procPrivacySetWindowPos   = privacyUser32.NewProc("SetWindowPos")
	procPrivacyUpdateWindow   = privacyUser32.NewProc("UpdateWindow")
	procPrivacyInvalidateRect = privacyUser32.NewProc("InvalidateRect")
	procPrivacyBeginPaint     = privacyUser32.NewProc("BeginPaint")
	procPrivacyEndPaint       = privacyUser32.NewProc("EndPaint")
	procPrivacyFillRect       = privacyUser32.NewProc("FillRect")
	procPrivacyGetClientRect  = privacyUser32.NewProc("GetClientRect")
	procPrivacySetTimer       = privacyUser32.NewProc("SetTimer")
	procPrivacyKillTimer      = privacyUser32.NewProc("KillTimer")
	procPrivacyGetSysMetrics  = privacyUser32.NewProc("GetSystemMetrics")
	procPrivacySetLayered     = privacyUser32.NewProc("SetLayeredWindowAttributes")
	procPrivacySetAffinity    = privacyUser32.NewProc("SetWindowDisplayAffinity")
	procPrivacyEnumMonitors   = privacyUser32.NewProc("EnumDisplayMonitors")
	procPrivacySetHookEx      = privacyUser32.NewProc("SetWindowsHookExW")
	procPrivacyUnhookEx       = privacyUser32.NewProc("UnhookWindowsHookEx")
	procPrivacyCallNextHook   = privacyUser32.NewProc("CallNextHookEx")
	procPrivacyGetKeyState    = privacyUser32.NewProc("GetAsyncKeyState")
	procPrivacyGetStockObject = privacyGdi32.NewProc("GetStockObject")
	powrprofDLL               = syscall.NewLazyDLL("powrprof.dll")
	procSetSuspend            = powrprofDLL.NewProc("SetSuspendState")
)

const (
	privacyWSPopup          = 0x80000000
	privacyWSExTopmost      = 0x00000008
	privacyWSExTransparent  = 0x00000020
	privacyWSExToolWindow   = 0x00000080
	privacyWSExLayered      = 0x00080000
	privacyWSExNoActivate   = 0x08000000
	privacyLWAAlpha         = 0x00000002
	privacyWDAExcludeCap    = 0x00000011 // WDA_EXCLUDEFROMCAPTURE (Win10 2004+ / Win11)
	privacyWMClose          = 0x0010
	privacyWMDestroy        = 0x0002
	privacyWMPaint          = 0x000F
	privacyWMEraseBkgnd     = 0x0014
	privacyWMNCHitTest      = 0x0084
	privacyWMTimer          = 0x0113
	privacyBlackBrush       = 4 // BLACK_BRUSH
	privacySWPNoActivate    = 0x0010
	privacySWPShowWindow    = 0x0040
	privacySWPNoMove        = 0x0002
	privacySWPNoSize        = 0x0001
	privacyTopmostTimerID   = 1
	privacyWHKeyboardLL     = 13
	privacyWHMouseLL        = 14
	privacyLLKHFInjected    = 0x10
	privacyLLMHFInjected    = 0x01
)

type privacyRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type privacyPaintStruct struct {
	HDC       uintptr
	FErase    int32
	RcPaint   privacyRect
	FRestore  int32
	FIncUpd   int32
	RgbRes    [32]byte
}

type privacyWndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type privacyMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PtX     int32
	PtY     int32
}

type privacyKbdLLHookStruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type privacyMouseLLHookStruct struct {
	PtX         int32
	PtY         int32
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

// SleepSystem puts Windows into real S3/Modern Standby sleep (not hibernate).
func SleepSystem() error {
	if procSetSuspend.Find() != nil {
		return syscall.Errno(127)
	}
	r, _, err := procSetSuspend.Call(0, 0, 0) // Hibernate=FALSE, Force=FALSE, DisableWakeEvent=FALSE
	if r == 0 {
		return err
	}
	return nil
}

func IsPrivacyBlackoutActive() bool {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	return privacyActive
}

func virtualScreenBounds() privacyRect {
	x, _, _ := procPrivacyGetSysMetrics.Call(76) // SM_XVIRTUALSCREEN
	y, _, _ := procPrivacyGetSysMetrics.Call(77) // SM_YVIRTUALSCREEN
	w, _, _ := procPrivacyGetSysMetrics.Call(78) // SM_CXVIRTUALSCREEN
	h, _, _ := procPrivacyGetSysMetrics.Call(79) // SM_CYVIRTUALSCREEN
	vx, vy, vw, vh := int32(x), int32(y), int32(w), int32(h)
	if vw <= 0 || vh <= 0 {
		w0, _, _ := procPrivacyGetSysMetrics.Call(0)
		h0, _, _ := procPrivacyGetSysMetrics.Call(1)
		return privacyRect{Left: 0, Top: 0, Right: int32(w0), Bottom: int32(h0)}
	}
	return privacyRect{Left: vx, Top: vy, Right: vx + vw, Bottom: vy + vh}
}

var (
	privacyMonRectsMu sync.Mutex
	privacyMonRects   []privacyRect
)

func privacyEnumMonitorProc(_, _, lprcMonitor, _ uintptr) uintptr {
	if lprcMonitor != 0 {
		rc := *(*privacyRect)(unsafe.Pointer(lprcMonitor))
		if rc.Right > rc.Left && rc.Bottom > rc.Top {
			privacyMonRects = append(privacyMonRects, rc)
		}
	}
	return 1
}

func enumeratePrivacyMonitorRects() []privacyRect {
	privacyMonRectsMu.Lock()
	defer privacyMonRectsMu.Unlock()
	privacyMonRects = nil
	if procPrivacyEnumMonitors.Find() == nil && privacyMonCB != 0 {
		procPrivacyEnumMonitors.Call(0, 0, privacyMonCB, 0)
	}
	if len(privacyMonRects) == 0 {
		return []privacyRect{virtualScreenBounds()}
	}
	out := make([]privacyRect, len(privacyMonRects))
	copy(out, privacyMonRects)
	return out
}

func privacyKeyDown(vk uintptr) bool {
	st, _, _ := procPrivacyGetKeyState.Call(vk)
	return (uint16(st) & 0x8000) != 0
}

// privacyLowLevelKBHook allows remote SendInput (LLKHF_INJECTED) through while
// blocking local physical keyboard input during privacy blackout.
// Local emergency escape: Ctrl+Alt+Shift+P immediately exits privacy blackout.
func privacyLowLevelKBHook(nCode int32, wParam, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 {
		info := (*privacyKbdLLHookStruct)(unsafe.Pointer(lParam))
		if (info.Flags & privacyLLKHFInjected) != 0 {
			r, _, _ := procPrivacyCallNextHook.Call(0, uintptr(nCode), wParam, lParam)
			return r
		}
		// Emergency local unlock: Ctrl+Alt+Shift+P (VK_P = 0x50)
		if info.VkCode == 0x50 && privacyKeyDown(0x11) && privacyKeyDown(0x12) && privacyKeyDown(0x10) {
			go SetPrivacyBlackout(false)
			return 1
		}
		return 1
	}
	r, _, _ := procPrivacyCallNextHook.Call(0, uintptr(nCode), wParam, lParam)
	return r
}

// privacyLowLevelMouseHook allows remote SendInput (LLMHF_INJECTED) through
// while blocking local physical mouse movement/clicks during privacy blackout.
func privacyLowLevelMouseHook(nCode int32, wParam, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 {
		info := (*privacyMouseLLHookStruct)(unsafe.Pointer(lParam))
		if (info.Flags & privacyLLMHFInjected) != 0 {
			r, _, _ := procPrivacyCallNextHook.Call(0, uintptr(nCode), wParam, lParam)
			return r
		}
		return 1
	}
	r, _, _ := procPrivacyCallNextHook.Call(0, uintptr(nCode), wParam, lParam)
	return r
}

func privacyOverlayWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case privacyWMNCHitTest:
		return ^uintptr(0) // HTTRANSPARENT (-1): 100% click-through
	case privacyWMEraseBkgnd:
		var rc privacyRect
		procPrivacyGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		brush, _, _ := procPrivacyGetStockObject.Call(privacyBlackBrush)
		procPrivacyFillRect.Call(wParam, uintptr(unsafe.Pointer(&rc)), brush)
		return 1
	case privacyWMPaint:
		var ps privacyPaintStruct
		hdc, _, _ := procPrivacyBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			var rc privacyRect
			procPrivacyGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			brush, _, _ := procPrivacyGetStockObject.Call(privacyBlackBrush)
			procPrivacyFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
			procPrivacyEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		return 0
	case privacyWMTimer:
		if wParam == privacyTopmostTimerID {
			hwndTopmost := ^uintptr(0) // HWND_TOPMOST (-1)
			procPrivacySetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, privacySWPNoMove|privacySWPNoSize|privacySWPNoActivate|privacySWPShowWindow)
		}
		return 0
	case privacyWMClose:
		procPrivacyKillTimer.Call(hwnd, privacyTopmostTimerID)
		procPrivacyDestroyWindow.Call(hwnd)
		return 0
	case privacyWMDestroy:
		return 0
	}
	r, _, _ := procPrivacyDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

// SetPrivacyBlackout covers every local physical monitor with its own click-through,
// capture-excluded black overlay window (WDA_EXCLUDEFROMCAPTURE) and blocks local
// physical keyboard/mouse input while allowing remote SendInput control uninterrupted.
func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	if privacyActive == on {
		privacyMu.Unlock()
		return
	}
	privacyActive = on
	if !on {
		hwnds := privacyOverlays
		done := privacyDoneCh
		privacyOverlays = nil
		privacyDoneCh = nil
		privacyMu.Unlock()
		for _, hwnd := range hwnds {
			if hwnd != 0 {
				procPrivacyPostMessage.Call(hwnd, privacyWMClose, 0, 0)
			}
		}
		if len(hwnds) > 0 && hwnds[0] != 0 {
			procPrivacyPostMessage.Call(hwnds[0], 0x0012, 0, 0) // WM_QUIT fallback
		}
		if done != nil {
			<-done
		}
		log.Printf("[privacy] Windows privacy blackout overlay closed")
		return
	}

	done := make(chan struct{})
	privacyDoneCh = done
	privacyMu.Unlock()

	go runWindowsPrivacyOverlay(done)
}

func runWindowsPrivacyOverlay(done chan struct{}) {
	defer close(done)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if procSetProcessDPIAware.Find() == nil {
		procSetProcessDPIAware.Call()
	}

	withInputDesktop(func() {
		hInst, _, _ := procPrivacyGetModule.Call(0)
		clsName, _ := syscall.UTF16PtrFromString("XDeskPrivacyBlackout")
		blackBrush, _, _ := procPrivacyGetStockObject.Call(privacyBlackBrush)

		privacyClassReg.Do(func() {
			privacyWndCB = syscall.NewCallback(privacyOverlayWndProc)
			privacyMonCB = syscall.NewCallback(privacyEnumMonitorProc)
			privacyKBHookCB = syscall.NewCallback(privacyLowLevelKBHook)
			privacyMSHookCB = syscall.NewCallback(privacyLowLevelMouseHook)
			wc := privacyWndClassExW{
				Size:       uint32(unsafe.Sizeof(privacyWndClassExW{})),
				WndProc:    privacyWndCB,
				Instance:   hInst,
				Background: blackBrush,
				ClassName:  clsName,
			}
			procPrivacyRegisterClass.Call(uintptr(unsafe.Pointer(&wc)))
		})

		rects := enumeratePrivacyMonitorRects()
		exStyle := uintptr(privacyWSExTopmost | privacyWSExTransparent | privacyWSExToolWindow | privacyWSExLayered | privacyWSExNoActivate)
		var created []uintptr

		for _, rc := range rects {
			w := rc.Right - rc.Left
			h := rc.Bottom - rc.Top
			hwnd, _, createErr := procPrivacyCreateWindow.Call(
				exStyle,
				uintptr(unsafe.Pointer(clsName)),
				0,
				uintptr(privacyWSPopup),
				uintptr(rc.Left), uintptr(rc.Top), uintptr(w), uintptr(h),
				0, 0, hInst, 0,
			)
			if hwnd == 0 {
				log.Printf("[privacy] failed to create blackout overlay window: %v", createErr)
				continue
			}
			procPrivacySetLayered.Call(hwnd, 0, 255, privacyLWAAlpha)
			if procPrivacySetAffinity.Find() == nil {
				r, _, affErr := procPrivacySetAffinity.Call(hwnd, privacyWDAExcludeCap)
				if r == 0 {
					log.Printf("[privacy] SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE) failed (%v); aborting overlay to avoid black stream", affErr)
					procPrivacyDestroyWindow.Call(hwnd)
					for _, prev := range created {
						procPrivacyDestroyWindow.Call(prev)
					}
					privacyMu.Lock()
					privacyActive = false
					privacyDoneCh = nil
					privacyMu.Unlock()
					return
				}
			}
			created = append(created, hwnd)
		}

		if len(created) == 0 {
			privacyMu.Lock()
			privacyActive = false
			privacyDoneCh = nil
			privacyMu.Unlock()
			return
		}

		privacyMu.Lock()
		stillOn := privacyActive
		if stillOn {
			privacyOverlays = created
		}
		privacyMu.Unlock()
		if !stillOn {
			for _, hwnd := range created {
				procPrivacyDestroyWindow.Call(hwnd)
			}
			return
		}

		kbHook, _, _ := procPrivacySetHookEx.Call(privacyWHKeyboardLL, privacyKBHookCB, hInst, 0)
		msHook, _, _ := procPrivacySetHookEx.Call(privacyWHMouseLL, privacyMSHookCB, hInst, 0)
		defer func() {
			if kbHook != 0 {
				procPrivacyUnhookEx.Call(kbHook)
			}
			if msHook != 0 {
				procPrivacyUnhookEx.Call(msHook)
			}
		}()

		hwndTopmost := ^uintptr(0) // HWND_TOPMOST (-1)
		for _, hwnd := range created {
			procPrivacySetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, privacySWPNoMove|privacySWPNoSize|privacySWPNoActivate|privacySWPShowWindow)
			procPrivacyInvalidateRect.Call(hwnd, 0, 1)
			procPrivacyUpdateWindow.Call(hwnd)
			procPrivacySetTimer.Call(hwnd, privacyTopmostTimerID, 1000, 0)
		}
		log.Printf("[privacy] Windows per-monitor blackout enabled (%d monitor(s), local input blocked; Ctrl+Alt+Shift+P to exit)", len(created))

		var m privacyMsg
		for {
			ret, _, _ := procPrivacyGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			procPrivacyTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
			procPrivacyDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
			if !IsPrivacyBlackoutActive() {
				break
			}
		}
		for _, hwnd := range created {
			procPrivacyKillTimer.Call(hwnd, privacyTopmostTimerID)
			procPrivacyDestroyWindow.Call(hwnd)
		}
	})
}
