//go:build windows

package viewer

import (
	"os"
	"path/filepath"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func utf16Ptr(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func loadWinViewerIcons(hInst uintptr) (uintptr, uintptr) {
	const (
		imageIcon      = 1
		lrLoadFromFile = 0x0010
	)
	big, _, _ := procLoadImageW.Call(hInst, 1, imageIcon, 32, 32, 0)
	small, _, _ := procLoadImageW.Call(hInst, 1, imageIcon, 16, 16, 0)
	if big != 0 || small != 0 {
		if small == 0 {
			small = big
		}
		if big == 0 {
			big = small
		}
		return big, small
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "icon.ico"),
			filepath.Join(dir, "icons", "icon.ico"),
			filepath.Join(dir, "..", "icons", "icon.ico"),
		)
	}
	candidates = append(candidates, filepath.Join("client", "src-tauri", "icons", "icon.ico"))
	for _, p := range candidates {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		ptr := uintptr(unsafe.Pointer(utf16Ptr(p)))
		big, _, _ = procLoadImageW.Call(0, ptr, imageIcon, 32, 32, lrLoadFromFile)
		small, _, _ = procLoadImageW.Call(0, ptr, imageIcon, 16, 16, lrLoadFromFile)
		if big != 0 || small != 0 {
			if small == 0 {
				small = big
			}
			if big == 0 {
				big = small
			}
			return big, small
		}
	}
	return 0, 0
}

func checkMenu(menu uintptr, id uintptr, checked bool) {
	flag := uintptr(mfUnchecked)
	if checked {
		flag = mfChecked
	}
	procCheckMenuItem.Call(menu, id, flag)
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

func handleWinDropFiles(hDrop uintptr, s *Session) {
	if hDrop == 0 {
		return
	}
	defer procDragFinish.Call(hDrop)
	if s == nil {
		return
	}
	cnt, _, _ := procDragQueryFileW.Call(hDrop, 0xFFFFFFFF, 0, 0)
	n := int(cnt)
	if n <= 0 {
		return
	}
	if n > 64 {
		n = 64
	}
	paths := make([]string, 0, n)
	for i := 0; i < n; i++ {
		need, _, _ := procDragQueryFileW.Call(hDrop, uintptr(i), 0, 0)
		if need == 0 || need > 4096 {
			continue
		}
		buf := make([]uint16, need+1)
		procDragQueryFileW.Call(hDrop, uintptr(i), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if p := windows.UTF16ToString(buf); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) > 0 {
		go func(files []string) {
			for _, p := range files {
				s.SendFile(p)
			}
		}(paths)
	}
}

var (
	comdlg32DLL         = windows.NewLazySystemDLL("comdlg32.dll")
	procGetOpenFileName = comdlg32DLL.NewProc("GetOpenFileNameW")
)

type openFileNameW struct {
	StructSize    uint32
	HwndOwner     uintptr
	HInstance     uintptr
	Filter        *uint16
	CustomFilter  *uint16
	MaxCustFilter uint32
	FilterIndex   uint32
	File          *uint16
	MaxFile       uint32
	FileTitle     *uint16
	MaxFileTitle  uint32
	InitialDir    *uint16
	Title         *uint16
	Flags         uint32
	FileOffset    uint16
	FileExtension uint16
	DefExt        *uint16
	CustData      uintptr
	Hook          uintptr
	TemplateName  *uint16
	PvReserved    uintptr
	DwReserved    uint32
	FlagsEx       uint32
}

// pickWinFileToSend opens a native Windows file picker without blocking the viewer message loop.
func pickWinFileToSend() string {
	const (
		ofnPathMustExist = 0x00000800
		ofnFileMustExist = 0x00001000
		ofnNoChangeDir   = 0x00000008
		ofnExplorer      = 0x00080000
	)
	fileBuf := make([]uint16, 4096)
	filter := utf16.Encode([]rune("所有文件 (*.*)\x00*.*\x00\x00"))
	title := utf16Ptr("选择要发送到远端的文件")
	ofn := openFileNameW{
		StructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		Filter:     &filter[0],
		File:       &fileBuf[0],
		MaxFile:    uint32(len(fileBuf)),
		Title:      title,
		Flags:      ofnPathMustExist | ofnFileMustExist | ofnNoChangeDir | ofnExplorer,
	}
	ret, _, _ := procGetOpenFileName.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return ""
	}
	return windows.UTF16ToString(fileBuf)
}

// winLowLevelKeyHook intercepts Win / Alt+Tab / Alt+Esc / Ctrl+Esc when the viewer
// window is focused so system shortcuts go to the remote host instead of local Windows.
func winLowLevelKeyHook(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) == 0 && lParam != 0 {
		winUI.mu.Lock()
		s := winUI.sess
		hwnd := winUI.hwnd
		capture := winUI.captureSysKeys
		winUI.mu.Unlock()
		if capture && s != nil && hwnd != 0 {
			fg, _, _ := procGetForegroundWindow.Call()
			if fg == hwnd {
				kb := (*kbdLLHookStruct)(unsafe.Pointer(lParam))
				if (kb.Flags & 0x10) == 0 { // skip LLKHF_INJECTED
					vk := uint16(kb.VkCode & 0xffff)
					altDown := (kb.Flags & 0x20) != 0
					intercept := vk == 0x5B || vk == 0x5C || // VK_LWIN / VK_RWIN
						(vk == 0x09 && altDown) || // Alt+Tab
						(vk == 0x1B && (altDown || keyDown(0x11))) // Alt+Esc / Ctrl+Esc
					if intercept {
						down := wParam == wmKeyDown || wParam == wmSysKeyDown
						s.SendKey(vk, down)
						return 1
					}
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(0, nCode, wParam, lParam)
	return ret
}
