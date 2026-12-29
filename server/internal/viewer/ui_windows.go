//go:build windows

package viewer

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetModuleHandleW        = kernel32DLL.NewProc("GetModuleHandleW")
	procGlobalAlloc             = kernel32DLL.NewProc("GlobalAlloc")
	procGlobalLock              = kernel32DLL.NewProc("GlobalLock")
	procGlobalUnlock            = kernel32DLL.NewProc("GlobalUnlock")
	procSetProcessDpiAwareness  = user32DLL.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware      = user32DLL.NewProc("SetProcessDPIAware")
	procRegisterClassExW        = user32DLL.NewProc("RegisterClassExW")
	procCreateWindowExW         = user32DLL.NewProc("CreateWindowExW")
	procDefWindowProcW          = user32DLL.NewProc("DefWindowProcW")
	procShowWindow              = user32DLL.NewProc("ShowWindow")
	procUpdateWindow            = user32DLL.NewProc("UpdateWindow")
	procDestroyWindow           = user32DLL.NewProc("DestroyWindow")
	procPostQuitMessage         = user32DLL.NewProc("PostQuitMessage")
	procPostMessageW            = user32DLL.NewProc("PostMessageW")
	procGetMessageW             = user32DLL.NewProc("GetMessageW")
	procTranslateMessage        = user32DLL.NewProc("TranslateMessage")
	procDispatchMessageW        = user32DLL.NewProc("DispatchMessageW")
	procSetWindowTextW          = user32DLL.NewProc("SetWindowTextW")
	procGetClientRect           = user32DLL.NewProc("GetClientRect")
	procGetWindowRect           = user32DLL.NewProc("GetWindowRect")
	procGetWindowPlacement      = user32DLL.NewProc("GetWindowPlacement")
	procSetWindowPlacement      = user32DLL.NewProc("SetWindowPlacement")
	procGetSystemMetrics        = user32DLL.NewProc("GetSystemMetrics")
	procLoadCursorW             = user32DLL.NewProc("LoadCursorW")
	procLoadImageW              = user32DLL.NewProc("LoadImageW")
	procDrawIconEx              = user32DLL.NewProc("DrawIconEx")
	procSendMessageW            = user32DLL.NewProc("SendMessageW")
	procSetCursor               = user32DLL.NewProc("SetCursor")
	procSetCursorPos            = user32DLL.NewProc("SetCursorPos")
	procGetCursorPos            = user32DLL.NewProc("GetCursorPos")
	procWindowFromPoint         = user32DLL.NewProc("WindowFromPoint")
	procShowCursor              = user32DLL.NewProc("ShowCursor")
	procClipCursor              = user32DLL.NewProc("ClipCursor")
	procSetCapture              = user32DLL.NewProc("SetCapture")
	procReleaseCapture          = user32DLL.NewProc("ReleaseCapture")
	procClientToScreen          = user32DLL.NewProc("ClientToScreen")
	procGetKeyState             = user32DLL.NewProc("GetKeyState")
	procGetForegroundWindow     = user32DLL.NewProc("GetForegroundWindow")
	procGetFocus                = user32DLL.NewProc("GetFocus")
	procSetWindowsHookExW       = user32DLL.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx     = user32DLL.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx          = user32DLL.NewProc("CallNextHookEx")
	procGetWindowLongPtrW       = user32DLL.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW       = user32DLL.NewProc("SetWindowLongPtrW")
	procSetWindowPos            = user32DLL.NewProc("SetWindowPos")
	procMonitorFromWindow       = user32DLL.NewProc("MonitorFromWindow")
	procGetMonitorInfoW         = user32DLL.NewProc("GetMonitorInfoW")
	procRegisterRawInputDevices = user32DLL.NewProc("RegisterRawInputDevices")
	procGetRawInputData         = user32DLL.NewProc("GetRawInputData")
	procOpenClipboard           = user32DLL.NewProc("OpenClipboard")
	procCloseClipboard          = user32DLL.NewProc("CloseClipboard")
	procEmptyClipboard          = user32DLL.NewProc("EmptyClipboard")
	procGetClipboardData        = user32DLL.NewProc("GetClipboardData")
	procSetClipboardData        = user32DLL.NewProc("SetClipboardData")
	shell32DLL                  = windows.NewLazySystemDLL("shell32.dll")
	procDragAcceptFiles         = shell32DLL.NewProc("DragAcceptFiles")
	procDragQueryFileW          = shell32DLL.NewProc("DragQueryFileW")
	procDragFinish              = shell32DLL.NewProc("DragFinish")
	imm32DLL                    = windows.NewLazySystemDLL("imm32.dll")
	procImmAssociateContext     = imm32DLL.NewProc("ImmAssociateContext")
	procMapVirtualKeyW          = user32DLL.NewProc("MapVirtualKeyW")
)

const (
	wsOverlappedWindow = 0x00CF0000
	wsClipChildren     = 0x02000000
	wsVisible          = 0x10000000
	wsPopup            = 0x80000000
	wsMaximize         = 0x01000000

	wmDestroy           = 0x0002
	wmMove              = 0x0003
	wmSize              = 0x0005
	wmActivate          = 0x0006
	wmSetFocus          = 0x0007
	wmKillFocus         = 0x0008
	wmClose             = 0x0010
	wmEraseBkgnd        = 0x0014
	wmSettingChange     = 0x001A
	wmSetCursor         = 0x0020
	wmGetMinMaxInfo     = 0x0024
	wmDisplayChange     = 0x007E
	wmSetIcon           = 0x0080
	wmInput             = 0x00FF
	wmKeyDown           = 0x0100
	wmKeyUp             = 0x0101
	wmSysKeyDown        = 0x0104
	wmSysKeyUp          = 0x0105
	wmCommand           = 0x0111
	wmMouseMove         = 0x0200
	wmLButtonDown       = 0x0201
	wmLButtonUp         = 0x0202
	wmRButtonDown       = 0x0204
	wmRButtonUp         = 0x0205
	wmMButtonDown       = 0x0207
	wmMButtonUp         = 0x0208
	wmMouseWheel        = 0x020A
	wmXButtonDown       = 0x020B
	wmMouseHWheel       = 0x020E
	wmXButtonUp         = 0x020C
	wmCaptureChanged    = 0x0215
	wmDropFiles         = 0x0233
	wmDpiChanged        = 0x02E0
	wmAppUpdateUI       = 0x8001
	wmAppCursorLock     = 0x8002
	wmAppRefreshCursor  = 0x8004
	wmAppRestoreDisplay = 0x8005
	wmAppHideDisplay    = 0x8006
	wmAppDetachedClosed = 0x8007
	wmAppThemeChanged   = 0x8008

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	// Command IDs
	cmdQualEco         = 1001
	cmdQualBalanced    = 1002
	cmdQualOriginal    = 1003
	cmdFPS30           = 1100
	cmdFPS60           = 1101
	cmdFPS120          = 1102
	cmdFPS144          = 1103
	cmdTransAuto       = 1201
	cmdTransTurn       = 1202
	cmdTransWS         = 1203
	cmdNextDisplay     = 1301
	cmdToggleAudio     = 1401
	cmdSyncClip        = 1402
	cmdToggleLock      = 1403
	cmdAutoMouse       = 1443
	cmdFullscreen      = 1404
	cmdDisconnect      = 1409
	cmdRemoteCursor    = 1410
	cmdHiddenCursor    = 1440
	cmdViewOnly        = 1442
	cmdLocalCursor     = 1441
	cmdRefreshStream   = 1412
	cmdChroma444       = 1413
	cmdCaptureSysKeys  = 1414
	cmdPrivacyBlackout = 1415
	cmdPowerLock       = 1416
	cmdPowerSleep      = 1417
	cmdPowerRestart    = 1418
	cmdPowerShutdown   = 1419
	cmdCmdCtrlSwap     = 1420
	cmdScreenshot      = 1421
	cmdMetricsHUD      = 1424
	cmdToolFiles       = 1435
	cmdToolTerminal    = 1436
	cmdToolWorkspace   = 1437
	cmdClipboardMode   = 1444
	cmdShortcutBase    = 1500
)

type wndClassExW struct {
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

type winPoint struct {
	X, Y int32
}

type winWindowPlacement struct {
	Length, Flags, ShowCmd   uint32
	MinPosition, MaxPosition winPoint
	NormalPosition           winRect
}

type minMaxInfo struct {
	PtReserved     winPoint
	PtMaxSize      winPoint
	PtMaxPosition  winPoint
	PtMinTrackSize winPoint
	PtMaxTrackSize winPoint
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type monitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

type rawInputDevice struct {
	UsagePage uint16
	Usage     uint16
	Flags     uint32
	Target    uintptr
}

type rawInputHeader struct {
	Type   uint32
	Size   uint32
	Device uintptr
	WParam uintptr
}

type rawMouse struct {
	Flags            uint16
	_                uint16
	Buttons          uint32
	RawButtons       uint32
	LastX            int32
	LastY            int32
	ExtraInformation uint32
}

type rawInputMouse struct {
	Header rawInputHeader
	Mouse  rawMouse
}

type winUIState struct {
	mu                sync.Mutex
	sess              *Session
	renderer          *winRenderer
	hwnd              uintptr
	videoHwnd         uintptr
	iconBig           uintptr
	iconSm            uintptr
	barItems          []barItem
	hoverBarID        int
	trackingBar       bool
	baseTitle         string
	statusText        string
	statsText         string
	quality           string
	fps               int
	maxFPS            int
	transport         string
	hiddenDisplays    map[uint32]bool
	detachedDisplays  map[uint32]bool
	displayTabs       []DisplayTab
	cursorShape       string
	audioOn           bool
	cursorLocked      bool
	rawMouseReady     bool
	keyboardHookReady bool
	remoteWantsLock   bool
	mouseMode         string
	remoteCursor      bool
	hiddenCursor      bool
	captureSysKeys    bool
	keyQueue          *nativeInputQueue
	fsBarHwnd         uintptr
	showMetrics       bool
	metricsHwnd       uintptr
	customCursor      uintptr
	videoButtons      winVideoButtons
	fullscreen        bool
	savedStyle        uintptr
	savedPlacement    winWindowPlacement
	lastClipText      string
	lastClipAttempt   *attempt
}

type kbdLLHookStruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

var (
	winUI = &winUIState{
		transport:   "auto",
		cursorShape: "default",
	}
	winWndProcOnce  sync.Once
	winWndProcCB    uintptr
	winVidWndProcCB uintptr
	winKBHookCB     uintptr
)

func EnqueueNativeFrame(data []byte, codec string, hdr10 bool) {
	winUI.mu.Lock()
	r := winUI.renderer
	winUI.mu.Unlock()
	if r != nil {
		r.enqueue(data, codec, hdr10)
	}
}

func SetNativeStatus(statusText, statsText string) {
	winUI.mu.Lock()
	if statusText != "\x00" {
		winUI.statusText = statusText
	}
	if statsText != "\x00" {
		winUI.statsText = statsText
	}
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppUpdateUI, 0, 0)
	}
}

func SetNativeStreamState(quality string, fps, _ int, _ string) {
	winUI.mu.Lock()
	winUI.quality = quality
	winUI.fps = fps
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppUpdateUI, 0, 0)
	}
}

func renderNativeDisplays(tabs []DisplayTab) {
	winUI.mu.Lock()
	winUI.displayTabs = tabs
	pruneHiddenDisplays(tabs, winUI.hiddenDisplays, winUI.detachedDisplays)
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppUpdateUI, 0, 0)
	}
}

func RestoreNativePointer() {
	winUI.mu.Lock()
	winUI.remoteCursor = false
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppRefreshCursor, 0, 0)
	}
}

func SetNativeMaxFPS(hz int) {
	winUI.mu.Lock()
	winUI.maxFPS = hz
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppUpdateUI, 0, 0)
	}
}

func SetNativeClipboard(text string) {
	winUI.mu.Lock()
	enabled := winUI.sess != nil && winUI.sess.routed().effectiveClipboard() != clipOff
	if enabled {
		winUI.lastClipText = text
		winUI.lastClipAttempt = winUI.sess.routed().attempt.Load()
	}
	winUI.mu.Unlock()
	if !enabled || text == "" {
		return
	}
	writeWinClipboardText(text)
}

func SetNativeClipboardImage(pngBytes []byte) {
	winUI.mu.Lock()
	enabled := winUI.sess != nil && winUI.sess.routed().clipboardImages()
	winUI.mu.Unlock()
	if !enabled || len(pngBytes) == 0 {
		return
	}
	writeWinClipboardPNG(pngBytes)
}

func SetNativeCursorShape(shape string) {
	winUI.mu.Lock()
	winUI.cursorShape = shape
	winUI.customCursor = 0
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppRefreshCursor, 0, 0)
	}
}

func SetNativeCursorImage(pngBase64 string, hotX, hotY int) {
	hcur := buildWinCursorFromPNG(pngBase64, hotX, hotY)
	if hcur == 0 {
		return
	}
	winUI.mu.Lock()
	winUI.customCursor = hcur
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppRefreshCursor, 0, 0)
	}
}

const (
	winCursorUnlock = iota
	winCursorLock
	winCursorUnlockAlign
)

func SetNativeCursorLock(locked bool, x, y int) {
	winUI.mu.Lock()
	hwnd := winUI.hwnd
	if hwnd == 0 {
		winUI.remoteWantsLock = locked
	}
	winUI.mu.Unlock()
	if hwnd != 0 {
		state, point := uintptr(winCursorUnlock), uintptr(0)
		if locked {
			state = winCursorLock
		} else if validCursorPosition(x, y) {
			state, point = winCursorUnlockAlign, uintptr(x)|uintptr(y)<<16
		}
		procPostMessageW.Call(hwnd, wmAppCursorLock, state, point)
	}
}

func SetNativeVideoRotation(degrees int) {
	winUI.mu.Lock()
	r := winUI.renderer
	winUI.mu.Unlock()
	if r != nil {
		r.setRotation(degrees)
	}
}

func layoutWinChildren(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	winUI.mu.Lock()
	vhwnd := winUI.videoHwnd
	r := winUI.renderer
	fs, revealed := winUI.fullscreen, winUI.fsBarHwnd != 0
	winUI.mu.Unlock()

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	cw := rc.Right - rc.Left
	ch := rc.Bottom - rc.Top
	layout := winToolbarLayout(fs, revealed, winDPI(hwnd))
	vh := ch - layout.videoTop
	if vh < 1 {
		vh = 1
	}
	if vhwnd != 0 {
		procMoveWindow.Call(vhwnd, 0, uintptr(layout.videoTop), uintptr(cw), uintptr(vh), 1)
	}
	if r != nil && cw > 0 && vh > 0 {
		r.setSize(uint32(cw), uint32(vh))
	}
	if revealed {
		if !positionWinFullscreenBar() {
			hideWinFullscreenBar()
		}
	} else if layout.barHeight > 0 {
		barRC := winRect{Right: cw, Bottom: layout.barHeight}
		procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&barRC)), 0)
	}
}

func RunNativeUI(ctx context.Context, title string, s *Session) {
	if ctx.Err() != nil {
		return
	}
	if s == nil {
		return
	}
	winUI.mu.Lock()
	winUI.mouseMode = s.cfg.SmartMouseMode
	winUI.mu.Unlock()
	initialTheme, _ := parseViewerTheme(os.Getenv("XDESK_THEME"))
	winViewerTheme.Store(int32(initialTheme))
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer releaseWinToolbarIcon()
	defer releaseWinChrome()
	shell := windows.NewLazySystemDLL("shell32.dll").NewProc("SetCurrentProcessExplicitAppUserModelID")
	if shell.Find() == nil {
		appID := windows.StringToUTF16Ptr("io.xdesk.client")
		shell.Call(uintptr(unsafe.Pointer(appID)))
	}

	// Enable Per-Monitor DPI v2 awareness (DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4)
	if procSetProcessDpiAwareness.Find() == nil {
		dpiCtx := int64(-4)
		procSetProcessDpiAwareness.Call(uintptr(dpiCtx))
	} else {
		procSetProcessDPIAware.Call()
	}

	normTransport := strings.ToLower(strings.TrimSpace(s.cfg.TransportMode))
	if normTransport != "turn" && normTransport != "ws-relay" {
		normTransport = "auto"
	}

	winUI.mu.Lock()
	winUI.sess = s
	winUI.baseTitle = title
	winUI.quality = s.cfg.Quality
	winUI.fps = s.cfg.FPSCap
	winUI.transport = normTransport
	winUI.audioOn = s.audio.on()
	winUI.mu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className := utf16Ptr("XDeskNativeViewerWindow")
	vidClassName := utf16Ptr("XDeskNativeViewerVideo")
	winWndProcOnce.Do(func() {
		winWndProcCB = syscall.NewCallback(winViewerWndProc)
		winVidWndProcCB = syscall.NewCallback(winVideoWndProc)
		winKBHookCB = syscall.NewCallback(winLowLevelKeyHook)
	})
	arrowCursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	iconBig, iconSm := loadWinViewerIcons(hInst)
	winUI.mu.Lock()
	winUI.iconBig = iconBig
	winUI.iconSm = iconSm
	winUI.mu.Unlock()

	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		Style:     0x0003, // CS_HREDRAW | CS_VREDRAW
		WndProc:   winWndProcCB,
		Instance:  hInst,
		Icon:      iconBig,
		Cursor:    arrowCursor,
		ClassName: className,
		IconSm:    iconSm,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	// Leave video class cursor nil so Win32 never flashes the default arrow over the stream during drags.
	vwc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		Style:     0x0003,
		WndProc:   winVidWndProcCB,
		Instance:  hInst,
		Cursor:    0,
		ClassName: vidClassName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&vwc)))

	sw, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	sh, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	winW, winH := int32(1280), int32(840)
	posX := (int32(sw) - winW) / 2
	posY := (int32(sh) - winH) / 2
	startMax := false
	if st, ok := loadViewerWindowState(); ok {
		winW = int32(st.Width)
		winH = int32(st.Height)
		startMax = st.Maximized
		vx, _, _ := procGetSystemMetrics.Call(76) // SM_XVIRTUALSCREEN
		vy, _, _ := procGetSystemMetrics.Call(77) // SM_YVIRTUALSCREEN
		vw, _, _ := procGetSystemMetrics.Call(78) // SM_CXVIRTUALSCREEN
		vh, _, _ := procGetSystemMetrics.Call(79) // SM_CYVIRTUALSCREEN
		if st.HasPos && int32(st.X) >= int32(vx)-winW/2 && int32(st.X) < int32(vx)+int32(vw)-80 && int32(st.Y) >= int32(vy) && int32(st.Y) < int32(vy)+int32(vh)-80 {
			posX = int32(st.X)
			posY = int32(st.Y)
		} else {
			posX = (int32(sw) - winW) / 2
			posY = (int32(sh) - winH) / 2
		}
	}
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		wsOverlappedWindow|wsClipChildren,
		uintptr(posX), uintptr(posY), uintptr(winW), uintptr(winH),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}
	defer context.AfterFunc(ctx, func() { procPostMessageW.Call(hwnd, wmClose, 0, 0) })()
	// Disable local IME on the viewer window so Chinese/CJK IME never hijacks keys (VK_PROCESSKEY 0xE5).
	if procImmAssociateContext.Find() == nil {
		procImmAssociateContext.Call(hwnd, 0)
	}
	procDragAcceptFiles.Call(hwnd, 1)
	if iconBig != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, 1, iconBig) // ICON_BIG
	}
	if iconSm != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, 0, iconSm) // ICON_SMALL
	}
	enableWinDarkTitleBar(hwnd)
	// Fit restored sizes to the actual monitor and DPI before showing the
	// window. Negative positions are valid on monitors above or to the left.
	work := winMonitorBounds(hwnd, false)
	minW, minH := winViewerMinimum(work, winDPI(hwnd))
	initial := fitWinBounds(posX, posY, max(winW, minW), max(winH, minH), work, 0)
	procSetWindowPos.Call(hwnd, 0, uintptr(initial.Left), uintptr(initial.Top),
		uintptr(initial.Right-initial.Left), uintptr(initial.Bottom-initial.Top), 0x0004|0x0020) // SWP_NOZORDER|SWP_FRAMECHANGED

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	barH := winToolbarLayout(false, false, winDPI(hwnd)).videoTop
	vw := rc.Right - rc.Left
	vh := rc.Bottom - rc.Top - barH
	if vh < 1 {
		vh = 1
	}

	videoHwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(vidClassName)),
		0,
		wsChild|wsVisible,
		0, uintptr(barH), uintptr(vw), uintptr(vh),
		hwnd, 0, hInst, 0,
	)
	if videoHwnd == 0 {
		procDestroyWindow.Call(hwnd)
		return
	}
	if procImmAssociateContext.Find() == nil {
		procImmAssociateContext.Call(videoHwnd, 0)
	}
	procDragAcceptFiles.Call(videoHwnd, 1)

	// Register Raw Input on main window for 1:1 relative mouse in 3D games.
	rid := rawInputDevice{UsagePage: 0x01, Usage: 0x02, Flags: 0, Target: hwnd}
	registered, _, _ := procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&rid)), 1, unsafe.Sizeof(rid))

	renderer := newWinRenderer(videoHwnd, s, uint32(vw), uint32(vh))

	winUI.mu.Lock()
	winUI.hwnd = hwnd
	winUI.rawMouseReady = registered != 0
	winUI.videoHwnd = videoHwnd
	winUI.renderer = renderer
	keys := newNativeInputQueue(64)
	winUI.keyQueue = keys
	winUI.mu.Unlock()
	keyCtx, stopKeys := context.WithCancel(ctx)
	defer stopKeys()
	go keys.run(keyCtx, s.sendKeyIf, s.ResetInput)

	// Install WH_KEYBOARD_LL (13) so Win / Alt+Tab / Alt+Esc / Ctrl+Esc stay inside the remote session when focused.
	kbHook, _, _ := procSetWindowsHookExW.Call(13, winKBHookCB, hInst, 0)
	winUI.mu.Lock()
	winUI.keyboardHookReady = kbHook != 0
	winUI.captureSysKeys = kbHook != 0
	winUI.mu.Unlock()
	if kbHook != 0 {
		defer procUnhookWindowsHookEx.Call(kbHook)
	}

	refreshWinTitleAndBar()
	if startMax {
		procShowWindow.Call(hwnd, 3) // SW_MAXIMIZE
	} else {
		procShowWindow.Call(hwnd, 5) // SW_SHOW
	}
	procUpdateWindow.Call(hwnd)
	procSetFocus.Call(hwnd)
	syncWinMouseMode(hwnd)

	themeContext, stopTheme := context.WithCancel(context.Background())
	defer stopTheme()
	go watchViewerTheme(themeContext, initialTheme, func(theme viewerTheme) {
		winViewerTheme.Store(int32(theme))
		procPostMessageW.Call(hwnd, wmAppThemeChanged, 0, 0)
	})

	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	stopKeys()
	winUI.mu.Lock()
	winUI.hwnd = 0
	winUI.keyQueue = nil
	winUI.videoHwnd = 0
	winUI.renderer = nil
	winUI.customCursor = 0
	winUI.mu.Unlock()
	clearWinCursorCache()

	renderer.stop()
	stopWinAudioLoop()
	s.Close()
}

func changeWinMouseMode(hwnd uintptr, s *Session, mode string) {
	if s == nil || s.ViewOnly() {
		return
	}
	winUI.mu.Lock()
	if !winUI.rawMouseReady {
		winUI.mu.Unlock()
		return
	}
	winUI.mouseMode = mode
	winUI.mu.Unlock()
	syncWinMouseMode(hwnd)
	s.saveNativePreferences(map[string]any{"smartMouseMode": mode})
}

func refreshWinTitleAndBar() {
	winUI.mu.Lock()
	hwnd := winUI.hwnd
	base := winUI.baseTitle
	if s := winUI.sess; s != nil && s.ViewOnly() {
		base += " · " + Localized("仅观看", "View only")
	}
	fs, bar := winUI.fullscreen, winUI.fsBarHwnd
	winUI.mu.Unlock()

	if hwnd == 0 {
		return
	}
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(utf16Ptr(base))))

	if fs {
		if bar != 0 {
			procInvalidateRect.Call(bar, 0, 0)
		}
		return
	}
	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	rc.Bottom = winToolbarLayout(false, false, winDPI(hwnd)).barHeight
	procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)), 0)
}

func winMouseFocused(hwnd uintptr, s *Session) bool {
	if hwnd == 0 || s == nil || s.ViewOnly() || s.hidden.Load() {
		return false
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	focus, _, _ := procGetFocus.Call()
	return foreground == hwnd && focus == hwnd
}

func syncWinMouseMode(hwnd uintptr) {
	winUI.mu.Lock()
	video, mode, remote := winUI.videoHwnd, winUI.mouseMode, winUI.remoteWantsLock
	winUI.mu.Unlock()
	lock := mode == "relative" || (mode != "absolute" && remote && winCursorOverVideo(video))
	applyWinCursorLock(hwnd, lock)
}

func applyWinCursorLock(hwnd uintptr, lock bool) {
	winUI.mu.Lock()
	s, video, ready, locked := winUI.sess, winUI.videoHwnd, winUI.rawMouseReady, winUI.cursorLocked
	winUI.mu.Unlock()
	lock = lock && ready && video != 0 && winMouseFocused(hwnd, s)
	if locked == lock {
		return
	}
	if lock {
		var rc winRect
		if ok, _, _ := procGetClientRect.Call(video, uintptr(unsafe.Pointer(&rc))); ok == 0 || rc.Right <= rc.Left || rc.Bottom <= rc.Top {
			return
		}
		tl := winPoint{X: rc.Left, Y: rc.Top}
		br := winPoint{X: rc.Right, Y: rc.Bottom}
		if ok, _, _ := procClientToScreen.Call(video, uintptr(unsafe.Pointer(&tl))); ok == 0 {
			return
		}
		if ok, _, _ := procClientToScreen.Call(video, uintptr(unsafe.Pointer(&br))); ok == 0 {
			return
		}
		clip := winRect{Left: tl.X, Top: tl.Y, Right: br.X, Bottom: br.Y}
		if ok, _, _ := procClipCursor.Call(uintptr(unsafe.Pointer(&clip))); ok == 0 {
			return
		}
		procShowCursor.Call(0)
	} else {
		procClipCursor.Call(0)
		procShowCursor.Call(1)
	}
	winUI.mu.Lock()
	winUI.cursorLocked = lock
	winUI.mu.Unlock()
	if lock {
		hideWinFullscreenBar()
	}
	winAlignedCursor = nil
	if s != nil {
		s.routed().mouse.reset()
	}
	refreshWinVideoCursor()
	refreshWinTitleAndBar()
}

func saveWinViewerGeometry(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	winUI.mu.Lock()
	fs := winUI.fullscreen
	winUI.mu.Unlock()
	if fs {
		return
	}
	maxed := isWinMaximized(hwnd)
	if maxed {
		if prev, ok := loadViewerWindowState(); ok {
			prev.Maximized = true
			saveViewerWindowState(prev)
			return
		}
	}
	var rc winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w := int(rc.Right - rc.Left)
	h := int(rc.Bottom - rc.Top)
	if w >= 760 && h >= 460 {
		saveViewerWindowState(viewerWindowState{
			X:         int(rc.Left),
			Y:         int(rc.Top),
			Width:     w,
			Height:    h,
			HasPos:    true,
			Maximized: maxed,
		})
	}
}

func toggleWinFullscreen(hwnd uintptr) {
	const swMaximized = 3
	const swRestore = 9
	gwlStyle := int32(-16)
	winUI.mu.Lock()
	fs := !winUI.fullscreen
	s := winUI.sess
	style, placement := winUI.savedStyle, winUI.savedPlacement
	winUI.mu.Unlock()
	if fs {
		placement.Length = uint32(unsafe.Sizeof(placement))
		if ok, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&placement))); ok == 0 {
			return
		}
		style, _, _ = procGetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle))
	}
	winUI.mu.Lock()
	winUI.fullscreen = fs
	if fs {
		winUI.savedStyle = style
		winUI.savedPlacement = placement
	}
	winUI.mu.Unlock()
	if fs {
		resetWinToolbarInput()
		monitor := winMonitorBounds(hwnd, true)
		if placement.ShowCmd == swMaximized {
			procShowWindow.Call(hwnd, swRestore)
		}
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle), (style&^(wsOverlappedWindow|wsMaximize))|wsPopup|wsVisible)
		procSetWindowPos.Call(
			hwnd, 0,
			uintptr(monitor.Left), uintptr(monitor.Top),
			uintptr(monitor.Right-monitor.Left), uintptr(monitor.Bottom-monitor.Top),
			0x0020|0x0040, // SWP_FRAMECHANGED | SWP_SHOWWINDOW
		)
		if s != nil {
			s.notifyTransientStatus(Localized("已进入全屏 · 按 F11 / Ctrl+Alt+F 或移至顶部退出", "Full screen · Press F11 / Ctrl+Alt+F or move to the top to exit"), 3000000000)
		}
	} else {
		hideWinFullscreenBar()
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle), style&^wsMaximize)
		procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, 0x0027) // FRAMECHANGED | NOSIZE | NOMOVE | NOZORDER
		procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&placement)))
	}
	enableWinDarkTitleBar(hwnd)
	layoutWinChildren(hwnd)
}
