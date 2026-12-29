//go:build windows

package viewer

import (
	"os"
	"path/filepath"
	"runtime"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"xdesk/server/internal/viewer/viewport"
	"xdesk/server/internal/winclipboard"
)

func utf16Ptr(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func winMonitorBounds(hwnd uintptr, fullscreen bool) winRect {
	if mon, _, _ := procMonitorFromWindow.Call(hwnd, 2); mon != 0 { // MONITOR_DEFAULTTONEAREST
		var mi monitorInfo
		mi.Size = uint32(unsafe.Sizeof(mi))
		if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			if fullscreen {
				return mi.Monitor
			}
			return mi.Work
		}
	}
	w, _, _ := procGetSystemMetrics.Call(0)
	h, _, _ := procGetSystemMetrics.Call(1)
	return winRect{Right: int32(w), Bottom: int32(h)}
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

// Toolbar icons belong to the native UI thread. Keep the shell's fixed
// window icons separate and replace only the DPI-specific toolbar handle.
var toolbarIcon struct {
	size   int32
	handle uintptr
}

var procLoadIconWithScaleDown = windows.NewLazySystemDLL("comctl32.dll").NewProc("LoadIconWithScaleDown")

func releaseWinToolbarIcon() {
	if toolbarIcon.handle != 0 {
		procDestroyIcon.Call(toolbarIcon.handle)
	}
	toolbarIcon.size, toolbarIcon.handle = 0, 0
}

func loadWinToolbarIcon(size int32, small uintptr) uintptr {
	if toolbarIcon.size == size {
		if toolbarIcon.handle != 0 {
			return toolbarIcon.handle
		}
		return small
	}
	releaseWinToolbarIcon()
	toolbarIcon.size = size
	if size == 16 && small != 0 {
		return small
	}
	module, _, _ := procGetModuleHandleW.Call(0)
	if procLoadIconWithScaleDown.Find() == nil {
		var icon uintptr
		result, _, _ := procLoadIconWithScaleDown.Call(module, 1, uintptr(size), uintptr(size), uintptr(unsafe.Pointer(&icon)))
		if int32(result) >= 0 && icon != 0 {
			toolbarIcon.handle = icon
			return icon
		}
	}
	// Debug builds may lack the v6 activation context. Pick an existing
	// larger resource so DrawIconEx still scales down at fractional DPI.
	for _, source := range []int32{16, 32, 48, 64, 128, 256} {
		if source < size {
			continue
		}
		icon, _, _ := procLoadImageW.Call(module, 1, 1, uintptr(source), uintptr(source), 0)
		if icon != 0 {
			toolbarIcon.handle = icon
			return icon
		}
		break
	}
	return small
}

func winVideoViewport(video uintptr) (x, y, w, h int, ready bool) {
	var rc winRect
	procGetClientRect.Call(video, uintptr(unsafe.Pointer(&rc)))
	w, h = int(rc.Right-rc.Left), int(rc.Bottom-rc.Top)
	winUI.mu.Lock()
	r := winUI.renderer
	winUI.mu.Unlock()
	if r == nil || w <= 0 || h <= 0 {
		return
	}
	vw, vh := int(r.videoW.Load()), int(r.videoH.Load())
	if vw <= 0 || vh <= 0 {
		return
	}
	if rot := r.rotation.Load(); rot == 90 || rot == 270 {
		vw, vh = vh, vw
	}
	x, y, w, h, _ = viewport.Fit(w, h, vw, vh)
	return x, y, w, h, true
}

func normalizedWinMouse(video, lParam uintptr) (float64, float64) {
	x, y, w, h, _ := winVideoViewport(video)
	if w <= 1 || h <= 1 {
		return 0.5, 0.5
	}
	nx := float64(int(int16(lParam))-x) / float64(w-1)
	ny := float64(int(int16(lParam>>16))-y) / float64(h-1)
	return min(1, max(0, nx)), min(1, max(0, ny))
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
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return ""
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	size, _, _ := procGlobalSize.Call(h)
	units := size / 2
	if units == 0 {
		return ""
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(h)
	count := min(units, winclipboard.MaxTextUTF16Units)
	text := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), int(count))
	return winclipboard.TextFromUTF16(text, units > count)
}

func writeWinClipboardText(text string) {
	u16 := utf16.Encode([]rune(text))
	u16 = append(u16, 0)
	bytesLen := uintptr(len(u16) * 2)

	h, _, _ := procGlobalAlloc.Call(gmemMoveable, bytesLen)
	if h == 0 {
		return
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		procGlobalFree.Call(h)
		return
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
	copy(dst, u16)
	procGlobalUnlock.Call(h)
	publishWinClipboard(cfUnicodeText, h)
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

// winLowLevelKeyHook intercepts Win / Alt+Tab / Alt+Esc / Ctrl+Esc when the viewer
// window is focused so system shortcuts go to the remote host instead of local Windows.
func winLowLevelKeyHook(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) == 0 && lParam != 0 && winUI.mu.TryLock() {
		s := winUI.sess
		hwnd := winUI.hwnd
		capture := winUI.captureSysKeys
		keys := winUI.keyQueue
		winUI.mu.Unlock()
		if capture && keys != nil && s != nil && !s.ViewOnly() && hwnd != 0 {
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
						if keys.Key(vk, down) {
							return 1
						}
					}
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(0, nCode, wParam, lParam)
	return ret
}
