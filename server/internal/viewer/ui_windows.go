//go:build windows

package viewer

import (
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
	procSetCapture              = user32DLL.NewProc("SetCapture")
	procReleaseCapture          = user32DLL.NewProc("ReleaseCapture")
	procClientToScreen          = user32DLL.NewProc("ClientToScreen")
	procGetKeyState             = user32DLL.NewProc("GetKeyState")
	procCreatePopupMenu         = user32DLL.NewProc("CreatePopupMenu")
	procAppendMenuW             = user32DLL.NewProc("AppendMenuW")
	procCheckMenuItem           = user32DLL.NewProc("CheckMenuItem")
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
	wsClipChildren     = 0x02000000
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
	wmMouseWheel     = 0x020A
	wmXButtonDown    = 0x020B
	wmXButtonUp      = 0x020C
	wmCaptureChanged = 0x0215
	wmAppUpdateUI    = 0x8001
	wmAppCursorLock = 0x8002
	wmAppStop       = 0x8003

	mfString    = 0x0000
	mfSeparator = 0x0800
	mfChecked   = 0x0008
	mfUnchecked = 0x0000

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	// Command IDs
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
	cmdRemoteCursor = 1410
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
	videoHwnd    uintptr
	barItems     []barItem
	hoverBarID   int
	trackingBar  bool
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
	remoteCursor bool
	capturing    bool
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
	winWndProcOnce  sync.Once
	winWndProcCB    uintptr
	winVidWndProcCB uintptr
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

func layoutWinChildren(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	winUI.mu.Lock()
	vhwnd := winUI.videoHwnd
	r := winUI.renderer
	fs := winUI.fullscreen
	winUI.mu.Unlock()

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	cw := rc.Right - rc.Left
	ch := rc.Bottom - rc.Top
	barH := winToolbarHeight(hwnd, fs)
	vh := ch - barH
	if vh < 1 {
		vh = 1
	}
	if vhwnd != 0 {
		procMoveWindow.Call(vhwnd, 0, uintptr(barH), uintptr(cw), uintptr(vh), 1)
	}
	if r != nil && cw > 0 && vh > 0 {
		r.setSize(uint32(cw), uint32(vh))
	}
	if barH > 0 {
		barRC := winRect{Left: 0, Top: 0, Right: cw, Bottom: barH}
		procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&barRC)), 0)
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
	vidClassName := utf16Ptr("XDeskNativeViewerVideo")
	winWndProcOnce.Do(func() {
		winWndProcCB = syscall.NewCallback(winViewerWndProc)
		winVidWndProcCB = syscall.NewCallback(winVideoWndProc)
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

	vwc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		Style:     0x0003,
		WndProc:   winVidWndProcCB,
		Instance:  hInst,
		Cursor:    arrowCursor,
		ClassName: vidClassName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&vwc)))

	sw, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	sh, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	winW, winH := int32(1280), int32(840)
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
		wsOverlappedWindow|wsClipChildren|wsVisible,
		uintptr(posX), uintptr(posY), uintptr(winW), uintptr(winH),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}
	enableWinDarkTitleBar(hwnd)
	// Force WM_NCCALCSIZE before measuring client area for the video child window.
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, 0x0001|0x0002|0x0004|0x0020) // SWP_NOSIZE|SWP_NOMOVE|SWP_NOZORDER|SWP_FRAMECHANGED

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	barH := winToolbarHeight(hwnd, false)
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

	// Register Raw Input on main window for 1:1 relative mouse in 3D games.
	rid := rawInputDevice{UsagePage: 0x01, Usage: 0x02, Flags: 0, Target: hwnd}
	procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&rid)), 1, unsafe.Sizeof(rid))

	renderer := newWinRenderer(videoHwnd, s, uint32(vw), uint32(vh))

	winUI.mu.Lock()
	winUI.hwnd = hwnd
	winUI.videoHwnd = videoHwnd
	winUI.renderer = renderer
	winUI.mu.Unlock()

	refreshWinTitleAndBar()
	procShowWindow.Call(hwnd, 5) // SW_SHOW
	procUpdateWindow.Call(hwnd)
	procSetFocus.Call(hwnd)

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
	winUI.videoHwnd = 0
	winUI.renderer = nil
	winUI.mu.Unlock()

	renderer.stop()
	stopWinAudioLoop()
	s.Close()
}

func checkMenu(menu uintptr, id uintptr, checked bool) {
	flag := uintptr(mfUnchecked)
	if checked {
		flag = mfChecked
	}
	procCheckMenuItem.Call(menu, id, flag)
}

func refreshWinTitleAndBar() {
	winUI.mu.Lock()
	hwnd := winUI.hwnd
	base := winUI.baseTitle
	fs := winUI.fullscreen
	winUI.mu.Unlock()

	if hwnd == 0 {
		return
	}
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(utf16Ptr(base))))

	barH := winToolbarHeight(hwnd, fs)
	if barH > 0 {
		var rc winRect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		barRC := winRect{Left: 0, Top: 0, Right: rc.Right - rc.Left, Bottom: barH}
		procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&barRC)), 0)
	}
}

func applyWinCursorLock(hwnd uintptr, lock bool) {
	winUI.mu.Lock()
	if winUI.cursorLocked == lock {
		winUI.mu.Unlock()
		return
	}
	winUI.cursorLocked = lock
	vhwnd := winUI.videoHwnd
	winUI.mu.Unlock()

	target := vhwnd
	if target == 0 {
		target = hwnd
	}
	if lock {
		var rc winRect
		procGetClientRect.Call(target, uintptr(unsafe.Pointer(&rc)))
		tl := winPoint{X: rc.Left, Y: rc.Top}
		br := winPoint{X: rc.Right, Y: rc.Bottom}
		procClientToScreen.Call(target, uintptr(unsafe.Pointer(&tl)))
		procClientToScreen.Call(target, uintptr(unsafe.Pointer(&br)))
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
	refreshWinTitleAndBar()
}

func toggleWinFullscreen(hwnd uintptr) {
	winUI.mu.Lock()
	fs := !winUI.fullscreen
	winUI.fullscreen = fs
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

		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle), (style&^wsOverlappedWindow)|wsPopup|wsVisible)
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
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle), style)
		procSetWindowPos.Call(
			hwnd, 0,
			uintptr(rc.Left), uintptr(rc.Top),
			uintptr(rc.Right-rc.Left), uintptr(rc.Bottom-rc.Top),
			0x0020|0x0040,
		)
	}
	layoutWinChildren(hwnd)
}

func normalizedWinMouse(videoHwnd uintptr, lParam uintptr) (float64, float64) {
	var rc winRect
	procGetClientRect.Call(videoHwnd, uintptr(unsafe.Pointer(&rc)))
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
	case "nwse-resize":
		return 32642 // IDC_SIZENWSE
	case "nesw-resize":
		return 32643 // IDC_SIZENESW
	case "wait":
		return 32514 // IDC_WAIT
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

	winUI.mu.Lock()
	owner := winUI.hwnd
	winUI.mu.Unlock()
	r, _, _ := procOpenClipboard.Call(owner)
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
		refreshWinTitleAndBar()
		go s.SetTransportMode("auto")
	case cmdTransTurn:
		winUI.mu.Lock()
		winUI.transport = "turn"
		winUI.mu.Unlock()
		refreshWinTitleAndBar()
		go s.SetTransportMode("turn")
	case cmdTransWS:
		winUI.mu.Lock()
		winUI.transport = "ws-relay"
		winUI.mu.Unlock()
		refreshWinTitleAndBar()
		go s.SetTransportMode("ws-relay")
	case cmdNextDisplay:
		go s.CycleDisplay()
	case cmdToggleAudio:
		winUI.mu.Lock()
		next := !winUI.audioOn
		winUI.audioOn = next
		winUI.mu.Unlock()
		s.SetAudio(next)
		refreshWinTitleAndBar()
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
	case cmdRemoteCursor:
		winUI.mu.Lock()
		next := !winUI.remoteCursor
		winUI.remoteCursor = next
		winUI.mu.Unlock()
		s.SetRemoteCursor(next)
	case cmdDisconnect:
		procDestroyWindow.Call(hwnd)
	}
}

func winVideoWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	winUI.mu.Lock()
	s := winUI.sess
	mainHwnd := winUI.hwnd
	locked := winUI.cursorLocked
	remoteCur := winUI.remoteCursor
	shape := winUI.cursorShape
	winUI.mu.Unlock()

	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmSetCursor:
		if (lParam & 0xffff) == 1 { // HTCLIENT
			if locked || remoteCur {
				procSetCursor.Call(0)
			} else {
				cur, _, _ := procLoadCursorW.Call(0, cursorIDForShape(shape))
				procSetCursor.Call(cur)
			}
			return 1
		}
	case wmMouseMove:
		if !locked && s != nil {
			nx, ny := normalizedWinMouse(hwnd, lParam)
			s.SendMouseAbs(nx, ny)
		}
		return 0
	case wmLButtonDown, wmLButtonUp, wmRButtonDown, wmRButtonUp, wmMButtonDown, wmMButtonUp, wmXButtonDown, wmXButtonUp:
		if mainHwnd != 0 && (msg == wmLButtonDown || msg == wmRButtonDown || msg == wmMButtonDown) {
			procSetFocus.Call(mainHwnd)
		}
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
			if down {
				winUI.mu.Lock()
				winUI.capturing = true
				winUI.mu.Unlock()
				procSetCapture.Call(hwnd)
			} else {
				winUI.mu.Lock()
				winUI.capturing = false
				winUI.mu.Unlock()
				procReleaseCapture.Call()
			}
			if locked {
				s.SendMouseButtonRel(btn, down)
			} else {
				nx, ny := normalizedWinMouse(hwnd, lParam)
				s.SendMouseButton(btn, down, nx, ny)
			}
		}
		return 0
	case wmCaptureChanged:
		winUI.mu.Lock()
		stolen := winUI.capturing && lParam != hwnd
		winUI.capturing = false
		winUI.mu.Unlock()
		if stolen && !locked && s != nil {
			go s.ResetInput()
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
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func winViewerWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	winUI.mu.Lock()
	s := winUI.sess
	locked := winUI.cursorLocked
	clipOn := winUI.clipEnabled
	hoverID := winUI.hoverBarID
	tracking := winUI.trackingBar
	winUI.mu.Unlock()

	switch msg {
	case wmAppUpdateUI:
		refreshWinTitleAndBar()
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
	case wmNCCalcSize:
		winUI.mu.Lock()
		fs := winUI.fullscreen
		winUI.mu.Unlock()
		if wParam != 0 && !fs {
			rc := (*winRect)(unsafe.Pointer(lParam))
			origTop := rc.Top
			procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
			if isWinMaximized(hwnd) {
				rc.Top = origTop + winResizeBorderY(hwnd)
			} else {
				rc.Top = origTop
			}
			return 0
		}
	case wmNCHitTest:
		winUI.mu.Lock()
		fs := winUI.fullscreen
		winUI.mu.Unlock()
		if !fs {
			pt := winPoint{
				X: int32(int16(lParam & 0xffff)),
				Y: int32(int16((lParam >> 16) & 0xffff)),
			}
			procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			var crc winRect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&crc)))
			cw := crc.Right - crc.Left
			dpi := winDPI(hwnd)
			barH := winToolbarHeight(hwnd, false)
			resizeTop := scaleDPI(5, dpi)
			cornerW := scaleDPI(8, dpi)
			if !isWinMaximized(hwnd) && pt.Y >= 0 && pt.Y < resizeTop {
				if pt.X < cornerW {
					return htTopLeft
				}
				if pt.X >= cw-cornerW {
					return htTopRight
				}
				return htTop
			}
			if pt.Y >= 0 && pt.Y < barH {
				if hitTestWinBar(pt.X, pt.Y) != barHitNone {
					return htClient
				}
				return htCaption
			}
		}
	case wmPaint:
		paintWinToolbar(hwnd)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		layoutWinChildren(hwnd)
		if s != nil {
			s.hidden.Store(wParam == 1) // SIZE_MINIMIZED = 1
			go s.sendVisibility()
		}
		return 0
	case wmSetCursor:
		if (lParam & 0xffff) == 1 { // HTCLIENT (toolbar area)
			curID := uintptr(32512) // IDC_ARROW
			if hoverID != barHitNone && hoverID != barHitWinMin && hoverID != barHitWinMax && hoverID != barHitWinClose {
				curID = 32649 // IDC_HAND
			}
			cur, _, _ := procLoadCursorW.Call(0, curID)
			procSetCursor.Call(cur)
			return 1
		}
	case wmMouseMove:
		mx := int32(int16(lParam & 0xffff))
		my := int32(int16((lParam >> 16) & 0xffff))
		nextHover := hitTestWinBar(mx, my)
		if !tracking {
			tme := trackMouseEventStruct{
				CbSize:    uint32(unsafe.Sizeof(trackMouseEventStruct{})),
				DwFlags:   0x00000002, // TME_LEAVE
				HwndTrack: hwnd,
			}
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			winUI.mu.Lock()
			winUI.trackingBar = true
			winUI.mu.Unlock()
		}
		if nextHover != hoverID {
			winUI.mu.Lock()
			winUI.hoverBarID = nextHover
			winUI.mu.Unlock()
			refreshWinTitleAndBar()
		}
		return 0
	case wmMouseLeave:
		winUI.mu.Lock()
		changed := winUI.hoverBarID != barHitNone
		winUI.hoverBarID = barHitNone
		winUI.trackingBar = false
		winUI.mu.Unlock()
		if changed {
			refreshWinTitleAndBar()
		}
		return 0
	case wmLButtonDown:
		mx := int32(int16(lParam & 0xffff))
		my := int32(int16((lParam >> 16) & 0xffff))
		handleWinBarClick(hwnd, mx, my)
		return 0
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
		}
		isMod := vk == 0x10 || vk == 0x11 || vk == 0x12 || vk == 0x5B || vk == 0x5C
		if s != nil && vk > 0 && (!isRepeat || !isMod) {
			s.SendKey(vk, true)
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
