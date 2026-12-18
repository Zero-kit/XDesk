//go:build windows

package viewer

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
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
	procGetSystemMetrics        = user32DLL.NewProc("GetSystemMetrics")
	procLoadCursorW             = user32DLL.NewProc("LoadCursorW")
	procSetCursor               = user32DLL.NewProc("SetCursor")
	procShowCursor              = user32DLL.NewProc("ShowCursor")
	procClipCursor              = user32DLL.NewProc("ClipCursor")
	procClientToScreen          = user32DLL.NewProc("ClientToScreen")
	procGetKeyState             = user32DLL.NewProc("GetKeyState")
	procCreateMenu              = user32DLL.NewProc("CreateMenu")
	procCreatePopupMenu         = user32DLL.NewProc("CreatePopupMenu")
	procAppendMenuW             = user32DLL.NewProc("AppendMenuW")
	procSetMenu                 = user32DLL.NewProc("SetMenu")
	procCheckMenuItem           = user32DLL.NewProc("CheckMenuItem")
	procDrawMenuBar             = user32DLL.NewProc("DrawMenuBar")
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
)

const (
	wsOverlappedWindow = 0x00CF0000
	wsVisible          = 0x10000000
	wsPopup            = 0x80000000

	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmActivate      = 0x0006
	wmKillFocus     = 0x0008
	wmClose         = 0x0010
	wmEraseBkgnd    = 0x0014
	wmSetCursor     = 0x0020
	wmInput         = 0x00FF
	wmKeyDown       = 0x0100
	wmKeyUp         = 0x0101
	wmSysKeyDown    = 0x0104
	wmSysKeyUp      = 0x0105
	wmCommand       = 0x0111
	wmMouseMove     = 0x0200
	wmLButtonDown   = 0x0201
	wmLButtonUp     = 0x0202
	wmRButtonDown   = 0x0204
	wmRButtonUp     = 0x0205
	wmMButtonDown   = 0x0207
	wmMButtonUp     = 0x0208
	wmMouseWheel    = 0x020A
	wmXButtonDown   = 0x020B
	wmXButtonUp     = 0x020C
	wmAppUpdateUI   = 0x8001
	wmAppCursorLock = 0x8002
	wmAppStop       = 0x8003

	mfString    = 0x0000
	mfPopup     = 0x0010
	mfSeparator = 0x0800
	mfChecked   = 0x0008
	mfUnchecked = 0x0000

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	// Menu command IDs
	cmdQualEco      = 1001
	cmdQualBalanced = 1002
	cmdQualOriginal = 1003
	cmdFPS60        = 1101
	cmdFPS120       = 1102
	cmdFPS144       = 1103
	cmdTransAuto    = 1201
	cmdTransTurn    = 1202
	cmdTransWS      = 1203
	cmdNextDisplay  = 1301
	cmdToggleAudio  = 1401
	cmdSyncClip     = 1402
	cmdToggleLock   = 1403
	cmdFullscreen   = 1404
	cmdCAD          = 1405
	cmdCSE          = 1406
	cmdWinD         = 1407
	cmdAltTab       = 1408
	cmdDisconnect   = 1409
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

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winPoint struct {
	X, Y int32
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
	mu           sync.Mutex
	sess         *Session
	renderer     *winRenderer
	hwnd         uintptr
	menuBar      uintptr
	baseTitle    string
	statusText   string
	statsText    string
	quality      string
	fps          int
	transport    string
	displayName  string
	cursorShape  string
	audioOn      bool
	clipEnabled  bool
	cursorLocked bool
	cursorHidden bool
	fullscreen   bool
	savedStyle   uintptr
	savedRect    winRect
	lastClipText string
}

var (
	winUI = &winUIState{
		transport:   "auto",
		cursorShape: "default",
	}
	winWndProcOnce sync.Once
	winWndProcCB   uintptr
)

func utf16Ptr(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func EnqueueNativeFrame(annexB []byte, isHEVC bool) {
	winUI.mu.Lock()
	r := winUI.renderer
	winUI.mu.Unlock()
	if r != nil {
		r.enqueue(annexB, isHEVC)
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

func SetNativeDisplay(name string) {
	winUI.mu.Lock()
	winUI.displayName = name
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppUpdateUI, 0, 0)
	}
}

func SetNativeClipboard(text string) {
	winUI.mu.Lock()
	enabled := winUI.clipEnabled
	if enabled {
		winUI.lastClipText = text
	}
	winUI.mu.Unlock()
	if !enabled || text == "" {
		return
	}
	writeWinClipboardText(text)
}

func SetNativeCursorShape(shape string) {
	winUI.mu.Lock()
	winUI.cursorShape = shape
	winUI.mu.Unlock()
}

func SetNativeCursorImage(_ string, _, _ int) {}

func SetNativeCursorLock(locked bool) {
	winUI.mu.Lock()
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		flag := uintptr(0)
		if locked {
			flag = 1
		}
		procPostMessageW.Call(hwnd, wmAppCursorLock, flag, 0)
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

func StopNativeUI() {
	winUI.mu.Lock()
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppStop, 0, 0)
	}
}

func RunNativeUI(title string, s *Session) {
	if s == nil {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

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
	winUI.clipEnabled = s.cfg.ClipboardEnabled
	winUI.mu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className := utf16Ptr("XDeskNativeViewerWindow")
	winWndProcOnce.Do(func() {
		winWndProcCB = syscall.NewCallback(winViewerWndProc)
	})
	arrowCursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW

	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		Style:     0x0003, // CS_HREDRAW | CS_VREDRAW
		WndProc:   winWndProcCB,
		Instance:  hInst,
		Cursor:    arrowCursor,
		ClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	menuBar := buildWinMenuBar()

	sw, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	sh, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	winW, winH := int32(1280), int32(800)
	posX := (int32(sw) - winW) / 2
	posY := (int32(sh) - winH) / 2
	if posX < 20 {
		posX = 20
	}
	if posY < 20 {
		posY = 20
	}

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		wsOverlappedWindow|wsVisible,
		uintptr(posX), uintptr(posY), uintptr(winW), uintptr(winH),
		0, menuBar, hInst, 0,
	)
	if hwnd == 0 {
		return
	}

	// Register Raw Input for 1:1 relative mouse in 3D games.
	rid := rawInputDevice{UsagePage: 0x01, Usage: 0x02, Flags: 0, Target: hwnd}
	procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&rid)), 1, unsafe.Sizeof(rid))

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	renderer := newWinRenderer(hwnd, s, uint32(rc.Right-rc.Left), uint32(rc.Bottom-rc.Top))

	winUI.mu.Lock()
	winUI.hwnd = hwnd
	winUI.menuBar = menuBar
	winUI.renderer = renderer
	winUI.mu.Unlock()

	refreshWinTitleAndMenus()
	procShowWindow.Call(hwnd, 5) // SW_SHOW
	procUpdateWindow.Call(hwnd)

	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	winUI.mu.Lock()
	winUI.hwnd = 0
	winUI.renderer = nil
	winUI.mu.Unlock()

	renderer.stop()
	stopWinAudioLoop()
	s.Close()
}

func buildWinMenuBar() uintptr {
	bar, _, _ := procCreateMenu.Call()

	qualMenu, _, _ := procCreatePopupMenu.Call()
	procAppendMenuW.Call(qualMenu, mfString, cmdQualEco, uintptr(unsafe.Pointer(utf16Ptr("省流"))))
	procAppendMenuW.Call(qualMenu, mfString, cmdQualBalanced, uintptr(unsafe.Pointer(utf16Ptr("均衡"))))
	procAppendMenuW.Call(qualMenu, mfString, cmdQualOriginal, uintptr(unsafe.Pointer(utf16Ptr("原画"))))
	procAppendMenuW.Call(bar, mfPopup, qualMenu, uintptr(unsafe.Pointer(utf16Ptr("画质"))))

	fpsMenu, _, _ := procCreatePopupMenu.Call()
	procAppendMenuW.Call(fpsMenu, mfString, cmdFPS60, uintptr(unsafe.Pointer(utf16Ptr("60 FPS"))))
	procAppendMenuW.Call(fpsMenu, mfString, cmdFPS120, uintptr(unsafe.Pointer(utf16Ptr("120 FPS"))))
	procAppendMenuW.Call(fpsMenu, mfString, cmdFPS144, uintptr(unsafe.Pointer(utf16Ptr("144 FPS"))))
	procAppendMenuW.Call(bar, mfPopup, fpsMenu, uintptr(unsafe.Pointer(utf16Ptr("帧率"))))

	transMenu, _, _ := procCreatePopupMenu.Call()
	procAppendMenuW.Call(transMenu, mfString, cmdTransAuto, uintptr(unsafe.Pointer(utf16Ptr("自动 (优先直连)"))))
	procAppendMenuW.Call(transMenu, mfString, cmdTransTurn, uintptr(unsafe.Pointer(utf16Ptr("TURN 中继 (UDP)"))))
	procAppendMenuW.Call(transMenu, mfString, cmdTransWS, uintptr(unsafe.Pointer(utf16Ptr("WS 中转 (单端口)"))))
	procAppendMenuW.Call(bar, mfPopup, transMenu, uintptr(unsafe.Pointer(utf16Ptr("连接模式"))))

	dispMenu, _, _ := procCreatePopupMenu.Call()
	procAppendMenuW.Call(dispMenu, mfString, cmdNextDisplay, uintptr(unsafe.Pointer(utf16Ptr("切换下一个显示器"))))
	procAppendMenuW.Call(bar, mfPopup, dispMenu, uintptr(unsafe.Pointer(utf16Ptr("显示器"))))

	actMenu, _, _ := procCreatePopupMenu.Call()
	procAppendMenuW.Call(actMenu, mfString, cmdToggleAudio, uintptr(unsafe.Pointer(utf16Ptr("开启远端声音"))))
	procAppendMenuW.Call(actMenu, mfString, cmdSyncClip, uintptr(unsafe.Pointer(utf16Ptr("发送本地剪贴板"))))
	procAppendMenuW.Call(actMenu, mfString, cmdToggleLock, uintptr(unsafe.Pointer(utf16Ptr("锁定/解锁鼠标 (Ctrl+Alt+L)"))))
	procAppendMenuW.Call(actMenu, mfString, cmdFullscreen, uintptr(unsafe.Pointer(utf16Ptr("切换全屏 (F11)"))))
	procAppendMenuW.Call(actMenu, mfSeparator, 0, 0)
	procAppendMenuW.Call(actMenu, mfString, cmdCAD, uintptr(unsafe.Pointer(utf16Ptr("发送 Ctrl+Alt+Del"))))
	procAppendMenuW.Call(actMenu, mfString, cmdCSE, uintptr(unsafe.Pointer(utf16Ptr("发送 Ctrl+Shift+Esc (任务管理器)"))))
	procAppendMenuW.Call(actMenu, mfString, cmdWinD, uintptr(unsafe.Pointer(utf16Ptr("发送 Win+D (显示桌面)"))))
	procAppendMenuW.Call(actMenu, mfString, cmdAltTab, uintptr(unsafe.Pointer(utf16Ptr("发送 Alt+Tab (切换窗口)"))))
	procAppendMenuW.Call(actMenu, mfSeparator, 0, 0)
	procAppendMenuW.Call(actMenu, mfString, cmdDisconnect, uintptr(unsafe.Pointer(utf16Ptr("断开并关闭"))))
	procAppendMenuW.Call(bar, mfPopup, actMenu, uintptr(unsafe.Pointer(utf16Ptr("操作"))))

	return bar
}

func checkMenu(menu uintptr, id uintptr, checked bool) {
	flag := uintptr(mfUnchecked)
	if checked {
		flag = mfChecked
	}
	procCheckMenuItem.Call(menu, id, flag)
}

func refreshWinTitleAndMenus() {
	winUI.mu.Lock()
	hwnd := winUI.hwnd
	menu := winUI.menuBar
	base := winUI.baseTitle
	status := winUI.statusText
	stats := winUI.statsText
	disp := winUI.displayName
	q := winUI.quality
	fps := winUI.fps
	tr := winUI.transport
	audioOn := winUI.audioOn
	locked := winUI.cursorLocked
	winUI.mu.Unlock()

	if hwnd == 0 {
		return
	}
	title := base
	if disp != "" {
		title += " [" + disp + "]"
	}
	if status != "" {
		title += " — " + status
	} else if stats != "" {
		title += " — " + stats
	}
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(utf16Ptr(title))))

	if menu != 0 {
		checkMenu(menu, cmdQualEco, q == "eco")
		checkMenu(menu, cmdQualBalanced, q == "balanced")
		checkMenu(menu, cmdQualOriginal, q == "original")
		checkMenu(menu, cmdFPS60, fps == 60)
		checkMenu(menu, cmdFPS120, fps == 120)
		checkMenu(menu, cmdFPS144, fps == 144)
		checkMenu(menu, cmdTransAuto, tr == "auto")
		checkMenu(menu, cmdTransTurn, tr == "turn")
		checkMenu(menu, cmdTransWS, tr == "ws-relay")
		checkMenu(menu, cmdToggleAudio, audioOn)
		checkMenu(menu, cmdToggleLock, locked)
		procDrawMenuBar.Call(hwnd)
	}
}

func applyWinCursorLock(hwnd uintptr, lock bool) {
	winUI.mu.Lock()
	if winUI.cursorLocked == lock {
		winUI.mu.Unlock()
		return
	}
	winUI.cursorLocked = lock
	winUI.mu.Unlock()

	if lock {
		var rc winRect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		tl := winPoint{X: rc.Left, Y: rc.Top}
		br := winPoint{X: rc.Right, Y: rc.Bottom}
		procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&tl)))
		procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&br)))
		clip := winRect{Left: tl.X, Top: tl.Y, Right: br.X, Bottom: br.Y}
		procClipCursor.Call(uintptr(unsafe.Pointer(&clip)))
		if !winUI.cursorHidden {
			procShowCursor.Call(0)
			winUI.cursorHidden = true
		}
	} else {
		procClipCursor.Call(0)
		if winUI.cursorHidden {
			procShowCursor.Call(1)
			winUI.cursorHidden = false
		}
	}
	refreshWinTitleAndMenus()
}

func toggleWinFullscreen(hwnd uintptr) {
	winUI.mu.Lock()
	fs := !winUI.fullscreen
	winUI.fullscreen = fs
	menu := winUI.menuBar
	winUI.mu.Unlock()

	gwlStyle := int32(-16)
	if fs {
		style, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle))
		var rc winRect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		winUI.mu.Lock()
		winUI.savedStyle = style
		winUI.savedRect = rc
		winUI.mu.Unlock()

		mon, _, _ := procMonitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
		var mi monitorInfo
		mi.Size = uint32(unsafe.Sizeof(mi))
		procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))

		procSetMenu.Call(hwnd, 0)
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle), (style &^ wsOverlappedWindow) | wsPopup | wsVisible)
		procSetWindowPos.Call(
			hwnd, 0,
			uintptr(mi.Monitor.Left), uintptr(mi.Monitor.Top),
			uintptr(mi.Monitor.Right-mi.Monitor.Left), uintptr(mi.Monitor.Bottom-mi.Monitor.Top),
			0x0020|0x0040, // SWP_FRAMECHANGED | SWP_SHOWWINDOW
		)
	} else {
		winUI.mu.Lock()
		style := winUI.savedStyle
		rc := winUI.savedRect
		winUI.mu.Unlock()
		if style == 0 {
			style = wsOverlappedWindow | wsVisible
		}
		procSetMenu.Call(hwnd, menu)
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle), style)
		procSetWindowPos.Call(
			hwnd, 0,
			uintptr(rc.Left), uintptr(rc.Top),
			uintptr(rc.Right-rc.Left), uintptr(rc.Bottom-rc.Top),
			0x0020|0x0040,
		)
	}
}

func normalizedWinMouse(hwnd uintptr, lParam uintptr) (float64, float64) {
	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	cw := float64(rc.Right - rc.Left)
	ch := float64(rc.Bottom - rc.Top)
	if cw <= 0 || ch <= 0 {
		return 0.5, 0.5
	}
	mx := float64(int16(lParam & 0xffff))
	my := float64(int16((lParam >> 16) & 0xffff))

	vx, vy, vw, vh := 0.0, 0.0, cw, ch
	winUI.mu.Lock()
	r := winUI.renderer
	winUI.mu.Unlock()
	if r != nil {
		rawW := float64(r.videoW.Load())
		rawH := float64(r.videoH.Load())
		rot := int(r.rotation.Load())
		if rot == 90 || rot == 270 {
			rawW, rawH = rawH, rawW
		}
		if rawW > 0 && rawH > 0 {
			viewRatio := cw / ch
			vidRatio := rawW / rawH
			if viewRatio > vidRatio {
				vw = ch * vidRatio
				vx = (cw - vw) * 0.5
			} else {
				vh = cw / vidRatio
				vy = (ch - vh) * 0.5
			}
		}
	}
	nx := (mx - vx) / vw
	ny := (my - vy) / vh
	if nx < 0 {
		nx = 0
	} else if nx > 1 {
		nx = 1
	}
	if ny < 0 {
		ny = 0
	} else if ny > 1 {
		ny = 1
	}
	return nx, ny
}

func cursorIDForShape(shape string) uintptr {
	switch shape {
	case "pointer":
		return 32649 // IDC_HAND
	case "text":
		return 32513 // IDC_IBEAM
	case "crosshair":
		return 32515 // IDC_CROSS
	case "ew-resize", "col-resize":
		return 32644 // IDC_SIZEWE
	case "ns-resize", "row-resize":
		return 32645 // IDC_SIZENS
	case "grab", "grabbing", "move", "all-scroll":
		return 32646 // IDC_SIZEALL
	case "not-allowed":
		return 32648 // IDC_NO
	default:
		return 32512 // IDC_ARROW
	}
}

func readWinClipboardText() string {
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return ""
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(h)
	return windows.UTF16PtrToString((*uint16)(unsafe.Pointer(ptr)))
}

func writeWinClipboardText(text string) {
	u16 := utf16.Encode([]rune(text))
	u16 = append(u16, 0)
	bytesLen := uintptr(len(u16) * 2)

	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()

	h, _, _ := procGlobalAlloc.Call(gmemMoveable, bytesLen)
	if h == 0 {
		return
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
	copy(dst, u16)
	procGlobalUnlock.Call(h)
	procSetClipboardData.Call(cfUnicodeText, h)
}

func keyDown(vk uintptr) bool {
	st, _, _ := procGetKeyState.Call(vk)
	return (uint16(st) & 0x8000) != 0
}

func handleWinCommand(hwnd uintptr, id uintptr) {
	winUI.mu.Lock()
	s := winUI.sess
	winUI.mu.Unlock()
	if s == nil {
		return
	}
	switch id {
	case cmdQualEco:
		s.SendStreamPrefs("eco", 0)
	case cmdQualBalanced:
		s.SendStreamPrefs("balanced", 0)
	case cmdQualOriginal:
		s.SendStreamPrefs("original", 0)
	case cmdFPS60:
		s.SendStreamPrefs("", 60)
	case cmdFPS120:
		s.SendStreamPrefs("", 120)
	case cmdFPS144:
		s.SendStreamPrefs("", 144)
	case cmdTransAuto:
		winUI.mu.Lock()
		winUI.transport = "auto"
		winUI.mu.Unlock()
		refreshWinTitleAndMenus()
		go s.SetTransportMode("auto")
	case cmdTransTurn:
		winUI.mu.Lock()
		winUI.transport = "turn"
		winUI.mu.Unlock()
		refreshWinTitleAndMenus()
		go s.SetTransportMode("turn")
	case cmdTransWS:
		winUI.mu.Lock()
		winUI.transport = "ws-relay"
		winUI.mu.Unlock()
		refreshWinTitleAndMenus()
		go s.SetTransportMode("ws-relay")
	case cmdNextDisplay:
		go s.CycleDisplay()
	case cmdToggleAudio:
		winUI.mu.Lock()
		next := !winUI.audioOn
		winUI.audioOn = next
		winUI.mu.Unlock()
		s.SetAudio(next)
		refreshWinTitleAndMenus()
	case cmdSyncClip:
		if txt := readWinClipboardText(); txt != "" {
			s.SendClipboard(txt)
		}
	case cmdToggleLock:
		winUI.mu.Lock()
		locked := winUI.cursorLocked
		winUI.mu.Unlock()
		applyWinCursorLock(hwnd, !locked)
	case cmdFullscreen:
		toggleWinFullscreen(hwnd)
	case cmdCAD:
		s.SendShortcut("Ctrl+Alt+Del")
	case cmdCSE:
		s.SendShortcut("Ctrl+Shift+Esc")
	case cmdWinD:
		s.SendShortcut("Win+D")
	case cmdAltTab:
		s.SendShortcut("Alt+Tab")
	case cmdDisconnect:
		procDestroyWindow.Call(hwnd)
	}
}

func winViewerWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	winUI.mu.Lock()
	s := winUI.sess
	r := winUI.renderer
	locked := winUI.cursorLocked
	clipOn := winUI.clipEnabled
	shape := winUI.cursorShape
	winUI.mu.Unlock()

	switch msg {
	case wmAppUpdateUI:
		refreshWinTitleAndMenus()
		return 0
	case wmAppCursorLock:
		applyWinCursorLock(hwnd, wParam != 0)
		return 0
	case wmAppStop:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmCommand:
		handleWinCommand(hwnd, wParam&0xffff)
		return 0
	case wmSize:
		if r != nil {
			w := uint32(lParam & 0xffff)
			h := uint32((lParam >> 16) & 0xffff)
			r.setSize(w, h)
		}
		if s != nil {
			s.hidden.Store(wParam == 1) // SIZE_MINIMIZED = 1
			go s.sendVisibility()
		}
		return 0
	case wmSetCursor:
		if (lParam & 0xffff) == 1 { // HTCLIENT
			if locked {
				procSetCursor.Call(0)
			} else {
				cur, _, _ := procLoadCursorW.Call(0, cursorIDForShape(shape))
				procSetCursor.Call(cur)
			}
			return 1
		}
	case wmEraseBkgnd:
		return 1
	case wmKillFocus:
		applyWinCursorLock(hwnd, false)
		if s != nil {
			go s.ResetInput()
		}
	case wmActivate:
		if (wParam & 0xffff) != 0 && clipOn && s != nil {
			if txt := readWinClipboardText(); txt != "" {
				winUI.mu.Lock()
				changed := txt != winUI.lastClipText
				if changed {
					winUI.lastClipText = txt
				}
				winUI.mu.Unlock()
				if changed {
					s.SendClipboard(txt)
				}
			}
		}
	case wmInput:
		if locked && s != nil {
			var raw rawInputMouse
			sz := uint32(unsafe.Sizeof(raw))
			ret, _, _ := procGetRawInputData.Call(lParam, 0x10000003, uintptr(unsafe.Pointer(&raw)), uintptr(unsafe.Pointer(&sz)), unsafe.Sizeof(raw.Header))
			if int32(ret) > 0 && raw.Header.Type == 0 && (raw.Mouse.Flags&0x01) == 0 {
				if raw.Mouse.LastX != 0 || raw.Mouse.LastY != 0 {
					s.SendMouseRel(int(raw.Mouse.LastX), int(raw.Mouse.LastY))
				}
			}
		}
		return 0
	case wmMouseMove:
		if !locked && s != nil {
			nx, ny := normalizedWinMouse(hwnd, lParam)
			s.SendMouseAbs(nx, ny)
		}
		return 0
	case wmLButtonDown, wmLButtonUp, wmRButtonDown, wmRButtonUp, wmMButtonDown, wmMButtonUp, wmXButtonDown, wmXButtonUp:
		if s != nil {
			btn := 0
			down := false
			switch msg {
			case wmLButtonDown:
				btn, down = 0, true
			case wmLButtonUp:
				btn, down = 0, false
			case wmRButtonDown:
				btn, down = 2, true
			case wmRButtonUp:
				btn, down = 2, false
			case wmMButtonDown:
				btn, down = 1, true
			case wmMButtonUp:
				btn, down = 1, false
			case wmXButtonDown, wmXButtonUp:
				down = msg == wmXButtonDown
				if ((wParam >> 16) & 0xffff) == 1 {
					btn = 3
				} else {
					btn = 4
				}
			}
			if locked {
				s.SendMouseButtonRel(btn, down)
			} else {
				nx, ny := normalizedWinMouse(hwnd, lParam)
				s.SendMouseButton(btn, down, nx, ny)
			}
		}
		return 0
	case wmMouseWheel:
		if s != nil {
			delta := int(int16((wParam >> 16) & 0xffff))
			if delta != 0 {
				s.SendMouseWheel(delta)
			}
		}
		return 0
	case wmKeyDown, wmSysKeyDown:
		vk := uint16(wParam & 0xffff)
		isRepeat := (lParam & (1 << 30)) != 0
		if !isRepeat {
			if vk == 0x7A { // F11
				toggleWinFullscreen(hwnd)
				return 0
			}
			if vk == 0x4C && keyDown(0x11) && keyDown(0x12) { // Ctrl+Alt+L
				applyWinCursorLock(hwnd, !locked)
				return 0
			}
			if vk == 0x56 && keyDown(0x11) && clipOn && s != nil { // Ctrl+V
				if txt := readWinClipboardText(); txt != "" {
					s.SendClipboard(txt)
				}
			}
			if s != nil && vk > 0 {
				s.SendKey(vk, true)
			}
		}
		return 0
	case wmKeyUp, wmSysKeyUp:
		vk := uint16(wParam & 0xffff)
		if s != nil && vk > 0 {
			s.SendKey(vk, false)
		}
		return 0
	case wmClose:
		applyWinCursorLock(hwnd, false)
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		applyWinCursorLock(hwnd, false)
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

var _ = fmt.Sprintf
