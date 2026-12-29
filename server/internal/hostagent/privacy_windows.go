//go:build windows

package hostagent

import (
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/hostagent/winservice"
)

var (
	privacyMu       sync.Mutex
	privacyActive   bool
	privacyWorker   *windowsPrivacyWorker
	privacyClassReg sync.Once
	privacyWndCB    uintptr
	privacyMonCB    uintptr
	privacyKBHookCB uintptr
	privacyMSHookCB uintptr
	privacyKeys     privacyShortcutKeys // Only used on the overlay's hook thread.

	privacyUser32             = syscall.NewLazyDLL("user32.dll")
	privacyKernel32           = syscall.NewLazyDLL("kernel32.dll")
	privacyGdi32              = syscall.NewLazyDLL("gdi32.dll")
	procPrivacyGetModule      = privacyKernel32.NewProc("GetModuleHandleW")
	procPrivacyRegisterClass  = privacyUser32.NewProc("RegisterClassExW")
	procPrivacyCreateWindow   = privacyUser32.NewProc("CreateWindowExW")
	procPrivacyDestroyWindow  = privacyUser32.NewProc("DestroyWindow")
	procPrivacyDefWindowProc  = privacyUser32.NewProc("DefWindowProcW")
	procPrivacyPostMessage    = privacyUser32.NewProc("PostMessageW")
	procPrivacySetThreadDPI   = privacyUser32.NewProc("SetThreadDpiAwarenessContext")
	procPrivacyPeekMessage    = privacyUser32.NewProc("PeekMessageW")
	procPrivacyWaitForMessage = privacyUser32.NewProc("MsgWaitForMultipleObjectsEx")
	procPrivacyTranslateMsg   = privacyUser32.NewProc("TranslateMessage")
	procPrivacyDispatchMsg    = privacyUser32.NewProc("DispatchMessageW")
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
	procPrivacyGetStockObject = privacyGdi32.NewProc("GetStockObject")
	powrprofDLL               = syscall.NewLazyDLL("powrprof.dll")
	procSetSuspend            = powrprofDLL.NewProc("SetSuspendState")
)

const (
	privacyWSPopup         = 0x80000000
	privacyWSExTopmost     = 0x00000008
	privacyWSExTransparent = 0x00000020
	privacyWSExToolWindow  = 0x00000080
	privacyWSExLayered     = 0x00080000
	privacyWSExNoActivate  = 0x08000000
	privacyLWAAlpha        = 0x00000002
	privacyWDAExcludeCap   = 0x00000011 // WDA_EXCLUDEFROMCAPTURE (Win10 2004+ / Win11)
	privacyWMPaint         = 0x000F
	privacyWMClose         = 0x0010
	privacyWMQuit          = 0x0012
	privacyWMEraseBkgnd    = 0x0014
	privacyWMNCHitTest     = 0x0084
	privacyWMTimer         = 0x0113
	privacyBlackBrush      = 4 // BLACK_BRUSH
	privacySWPNoActivate   = 0x0010
	privacySWPShowWindow   = 0x0040
	privacySWPNoMove       = 0x0002
	privacySWPNoSize       = 0x0001
	privacyWMDisplayChange = 0x007E
	privacyWMDPIChanged    = 0x02E0
	privacyWMRescan        = 0x8001
	privacyWHKeyboardLL    = 13
	privacyWHMouseLL       = 14
	privacyLLKHFInjected   = 0x10
	privacyLLKHFUp         = 0x80
	privacyLLMHFInjected   = 0x01
	privacyPMRemove        = 0x0001
	privacyQSAllInput      = 0x04ff
	privacyMWMOInputAvail  = 0x0004
)

type privacyPaintStruct struct {
	HDC      uintptr
	FErase   int32
	RcPaint  privacyRect
	FRestore int32
	FIncUpd  int32
	RgbRes   [32]byte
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
	Private uint32
}

type windowsPrivacyWorker struct {
	stop    windows.Handle
	covered atomic.Bool
	ready   chan struct{}
	done    chan struct{}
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

func privacyDisplayState() (bool, bool) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	if privacyWorker == nil {
		return false, false
	}
	select {
	case <-privacyWorker.ready:
		return true, privacyActive && privacyWorker.covered.Load()
	default:
		return false, false
	}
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

type privacyShortcutKeys uint8

func (keys *privacyShortcutKeys) press(vk uint32, up bool) bool {
	// VK_LSHIFT through VK_RMENU are consecutive pairs for Shift, Ctrl and Alt.
	if vk >= 0xa0 && vk <= 0xa5 {
		bit := privacyShortcutKeys(1) << (vk - 0xa0)
		if up {
			*keys &^= bit
		} else {
			*keys |= bit
		}
	}
	return vk == 0x50 && !up && *keys&0b000011 != 0 && *keys&0b001100 != 0 && *keys&0b110000 != 0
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
		if privacyKeys.press(info.VkCode, info.Flags&privacyLLKHFUp != 0) {
			go emergencyPrivacyOff()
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
	case privacyWMDisplayChange, privacyWMDPIChanged:
		// Reconcile from the pump. Creating or moving an overlay directly
		// in this callback can reenter it during a DPI transition.
		procPrivacyPostMessage.Call(hwnd, privacyWMRescan, 0, 0)
		return 0
	case privacyWMClose:
		procPrivacyDestroyWindow.Call(hwnd)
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
	if !on {
		worker := privacyWorker
		privacyActive = false
		if worker == nil {
			privacyMu.Unlock()
			return
		}
		if err := windows.SetEvent(worker.stop); err != nil {
			log.Printf("[privacy] signal Windows blackout shutdown: %v", err)
		}
		privacyMu.Unlock()
		select {
		case <-worker.done:
			log.Printf("[privacy] Windows privacy blackout overlay closed")
		case <-time.After(2 * time.Second):
			log.Printf("[privacy] Windows blackout thread is still shutting down")
		}
		return
	}
	if privacyWorker != nil {
		privacyMu.Unlock()
		return
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		privacyMu.Unlock()
		log.Printf("[privacy] create Windows blackout stop event: %v", err)
		return
	}
	worker := &windowsPrivacyWorker{stop: stop, ready: make(chan struct{}), done: make(chan struct{})}
	privacyActive = true
	privacyWorker = worker
	privacyMu.Unlock()

	go runWindowsPrivacyOverlay(worker)
	select {
	case <-worker.ready:
	case <-worker.done:
	case <-time.After(3 * time.Second):
		log.Print("[privacy] Windows overlay startup timed out")
		SetPrivacyBlackout(false)
	}
}

func runWindowsPrivacyOverlay(worker *windowsPrivacyWorker) {
	defer func() {
		privacyMu.Lock()
		_ = windows.CloseHandle(worker.stop)
		unexpected := privacyActive
		privacyActive = false
		privacyWorker = nil
		close(worker.done)
		privacyMu.Unlock()
		if unexpected {
			reportPrivacyChange()
		}
	}()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var previousDPI uintptr
	if procPrivacySetThreadDPI.Find() == nil {
		previousDPI, _, _ = procPrivacySetThreadDPI.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
	}
	if previousDPI != 0 {
		defer procPrivacySetThreadDPI.Call(previousDPI)
	}

	winservice.WithInputDesktop(func() {
		if !IsPrivacyBlackoutActive() {
			return
		}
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

		overlays := make(map[privacyRect]uintptr)
		destroy := func(hwnd uintptr) { procPrivacyDestroyWindow.Call(hwnd) }
		defer func() {
			for _, hwnd := range overlays {
				destroy(hwnd)
			}
		}()

		refresh := func() bool {
			rects := enumeratePrivacyMonitorRects()
			complete := reconcilePrivacyCover(overlays, rects, func(hwnd uintptr, rect privacyRect) uintptr {
				if hwnd != 0 && showPrivacyOverlay(hwnd, rect, false) {
					return hwnd
				}
				return createPrivacyOverlay(clsName, hInst, rect)
			}, destroy)
			if !complete && len(overlays) != 0 {
				// Continue covering the desktop with an existing capture-excluded
				// window if creating all of the new per-monitor windows failed.
				bounds := privacyCoverBounds(rects)
				for previous, hwnd := range overlays {
					if showPrivacyOverlay(hwnd, bounds, true) {
						delete(overlays, previous)
						if displaced := overlays[bounds]; displaced != 0 && displaced != hwnd {
							destroy(displaced)
						}
						overlays[bounds] = hwnd
						complete = true
						break
					}
				}
			}
			if worker.covered.Swap(complete) != complete {
				go reportPrivacyChange()
			}
			return complete
		}
		if !refresh() || !IsPrivacyBlackoutActive() {
			return
		}

		privacyKeys = 0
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

		timer, _, _ := procPrivacySetTimer.Call(0, 0, 1000, 0)
		if timer == 0 {
			log.Print("[privacy] could not start blackout topology checks")
			return
		}
		defer procPrivacyKillTimer.Call(0, timer)
		close(worker.ready)
		log.Printf("[privacy] Windows blackout enabled (%d overlay(s), Ctrl+Alt+Shift+P to exit)", len(overlays))
		pumpWindowsPrivacyMessages(worker.stop, timer, func() { refresh() })
	})
}

func createPrivacyOverlay(class *uint16, instance uintptr, rect privacyRect) uintptr {
	exStyle := uintptr(privacyWSExTopmost | privacyWSExTransparent | privacyWSExToolWindow | privacyWSExLayered | privacyWSExNoActivate)
	hwnd, _, createErr := procPrivacyCreateWindow.Call(
		exStyle, uintptr(unsafe.Pointer(class)), 0, privacyWSPopup,
		uintptr(rect.Left), uintptr(rect.Top), uintptr(rect.Right-rect.Left), uintptr(rect.Bottom-rect.Top),
		0, 0, instance, 0,
	)
	if hwnd == 0 {
		log.Printf("[privacy] failed to create blackout overlay window: %v", createErr)
		return 0
	}
	layered, _, _ := procPrivacySetLayered.Call(hwnd, 0, 255, privacyLWAAlpha)
	if layered != 0 && procPrivacySetAffinity.Find() == nil {
		excluded, _, affErr := procPrivacySetAffinity.Call(hwnd, privacyWDAExcludeCap)
		if excluded != 0 && showPrivacyOverlay(hwnd, rect, true) {
			return hwnd
		}
		log.Printf("[privacy] could not show a capture-excluded overlay: %v", affErr)
	}
	procPrivacyDestroyWindow.Call(hwnd)
	return 0
}

func showPrivacyOverlay(hwnd uintptr, rect privacyRect, move bool) bool {
	flags := uintptr(privacySWPNoActivate | privacySWPShowWindow)
	if !move {
		flags |= privacySWPNoMove | privacySWPNoSize
	}
	ok, _, _ := procPrivacySetWindowPos.Call(hwnd, ^uintptr(0), uintptr(rect.Left), uintptr(rect.Top),
		uintptr(rect.Right-rect.Left), uintptr(rect.Bottom-rect.Top), flags)
	if ok != 0 && move {
		procPrivacyInvalidateRect.Call(hwnd, 0, 1)
		procPrivacyUpdateWindow.Call(hwnd)
	}
	return ok != 0
}

func pumpWindowsPrivacyMessages(stop windows.Handle, timer uintptr, refresh func()) {
	var m privacyMsg
	for {
		result, _, err := procPrivacyWaitForMessage.Call(1, uintptr(unsafe.Pointer(&stop)),
			windows.INFINITE, privacyQSAllInput, privacyMWMOInputAvail)
		switch uint32(result) {
		case windows.WAIT_OBJECT_0:
			return
		case windows.WAIT_OBJECT_0 + 1:
			available, _, _ := procPrivacyPeekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, privacyPMRemove)
			if available == 0 {
				continue
			}
			if m.Message == privacyWMQuit {
				return
			}
			if m.Message == privacyWMRescan || (m.Message == privacyWMTimer && m.Hwnd == 0 && m.WParam == timer) {
				refresh()
				continue
			}
			procPrivacyTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
			procPrivacyDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
		default:
			log.Printf("[privacy] Windows blackout message wait failed: %v", err)
			return
		}
	}
}
