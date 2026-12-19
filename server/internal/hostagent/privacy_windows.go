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
	privacyOverlay  uintptr
	privacyDoneCh   chan struct{}
	privacyClassReg sync.Once
	privacyWndCB    uintptr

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
	procPrivacyShowWindow     = privacyUser32.NewProc("ShowWindow")
	procPrivacyGetSysMetrics  = privacyUser32.NewProc("GetSystemMetrics")
	procPrivacySetLayered     = privacyUser32.NewProc("SetLayeredWindowAttributes")
	procPrivacySetAffinity    = privacyUser32.NewProc("SetWindowDisplayAffinity")
	procPrivacyGetStockObject = privacyGdi32.NewProc("GetStockObject")
	powrprofDLL               = syscall.NewLazyDLL("powrprof.dll")
	procSetSuspend            = powrprofDLL.NewProc("SetSuspendState")
)

const (
	privacyWSPopup          = 0x80000000
	privacyWSVisible        = 0x10000000
	privacyWSExTopmost      = 0x00000008
	privacyWSExTransparent  = 0x00000020
	privacyWSExToolWindow   = 0x00000080
	privacyWSExLayered      = 0x00080000
	privacyWSExNoActivate   = 0x08000000
	privacyLWAAlpha         = 0x00000002
	privacyWDAExcludeCap    = 0x00000011 // WDA_EXCLUDEFROMCAPTURE (Win10 2004+ / Win11)
	privacyWMClose          = 0x0010
	privacyWMDestroy        = 0x0002
	privacyBlackBrush       = 4 // BLACK_BRUSH
)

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

func privacyOverlayWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case privacyWMClose:
		procPrivacyDestroyWindow.Call(hwnd)
		return 0
	case privacyWMDestroy:
		procPrivacyPostQuit.Call(0)
		return 0
	}
	r, _, _ := procPrivacyDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

// SetPrivacyBlackout covers the local physical display(s) with a click-through,
// capture-excluded black overlay window (WDA_EXCLUDEFROMCAPTURE) so the physical
// screen appears completely black while remote viewing & mouse/keyboard control
// continue working uninterrupted.
func SetPrivacyBlackout(on bool) {
	privacyMu.Lock()
	if privacyActive == on {
		privacyMu.Unlock()
		return
	}
	privacyActive = on
	if !on {
		hwnd := privacyOverlay
		done := privacyDoneCh
		privacyOverlay = 0
		privacyDoneCh = nil
		privacyMu.Unlock()
		if hwnd != 0 {
			procPrivacyPostMessage.Call(hwnd, privacyWMClose, 0, 0)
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

	withInputDesktop(func() {
		hInst, _, _ := procPrivacyGetModule.Call(0)
		clsName, _ := syscall.UTF16PtrFromString("XDeskPrivacyBlackout")
		blackBrush, _, _ := procPrivacyGetStockObject.Call(privacyBlackBrush)

		privacyClassReg.Do(func() {
			privacyWndCB = syscall.NewCallback(privacyOverlayWndProc)
			wc := privacyWndClassExW{
				Size:       uint32(unsafe.Sizeof(privacyWndClassExW{})),
				WndProc:    privacyWndCB,
				Instance:   hInst,
				Background: blackBrush,
				ClassName:  clsName,
			}
			procPrivacyRegisterClass.Call(uintptr(unsafe.Pointer(&wc)))
		})

		vx, _, _ := procPrivacyGetSysMetrics.Call(76) // SM_XVIRTUALSCREEN
		vy, _, _ := procPrivacyGetSysMetrics.Call(77) // SM_YVIRTUALSCREEN
		vw, _, _ := procPrivacyGetSysMetrics.Call(78) // SM_CXVIRTUALSCREEN
		vh, _, _ := procPrivacyGetSysMetrics.Call(79) // SM_CYVIRTUALSCREEN
		if int32(vw) <= 0 || int32(vh) <= 0 {
			vw, _, _ = procPrivacyGetSysMetrics.Call(0)
			vh, _, _ = procPrivacyGetSysMetrics.Call(1)
			vx, vy = 0, 0
		}

		exStyle := uintptr(privacyWSExTopmost | privacyWSExTransparent | privacyWSExToolWindow | privacyWSExLayered | privacyWSExNoActivate)
		hwnd, _, _ := procPrivacyCreateWindow.Call(
			exStyle,
			uintptr(unsafe.Pointer(clsName)),
			0,
			uintptr(privacyWSPopup|privacyWSVisible),
			vx, vy, vw, vh,
			0, 0, hInst, 0,
		)
		if hwnd == 0 {
			log.Printf("[privacy] failed to create blackout overlay window")
			privacyMu.Lock()
			privacyActive = false
			privacyDoneCh = nil
			privacyMu.Unlock()
			return
		}

		// Solid black visually on physical monitor, completely click-through for remote input,
		// and excluded from DXGI/WGC screen capture so the remote viewer sees the real desktop.
		procPrivacySetLayered.Call(hwnd, 0, 255, privacyLWAAlpha)
		if procPrivacySetAffinity.Find() == nil {
			r, _, _ := procPrivacySetAffinity.Call(hwnd, privacyWDAExcludeCap)
			if r == 0 {
				log.Printf("[privacy] WDA_EXCLUDEFROMCAPTURE unsupported on this OS build; closing overlay to avoid black stream")
				procPrivacyDestroyWindow.Call(hwnd)
				privacyMu.Lock()
				privacyActive = false
				privacyDoneCh = nil
				privacyMu.Unlock()
				return
			}
		}

		privacyMu.Lock()
		stillOn := privacyActive
		if stillOn {
			privacyOverlay = hwnd
		}
		privacyMu.Unlock()
		if !stillOn {
			procPrivacyDestroyWindow.Call(hwnd)
			return
		}

		procPrivacyShowWindow.Call(hwnd, 4) // SW_SHOWNOACTIVATE
		log.Printf("[privacy] Windows click-through capture-excluded blackout overlay enabled (%dx%d)", int32(vw), int32(vh))

		var m privacyMsg
		for {
			ret, _, _ := procPrivacyGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			procPrivacyTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
			procPrivacyDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
		}
	})
}
