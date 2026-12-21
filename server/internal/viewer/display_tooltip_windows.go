package viewer

import (
	"slices"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TOOLINFOW for rectangular tools on the viewer window.
type winToolInfo struct {
	size, flags     uint32
	owner, id       uintptr
	rect            winRect
	instance        uintptr
	text            *uint16
	param, reserved uintptr
}

type displayTip struct {
	rect winRect
	text string
}

var displayTips struct {
	hwnd    uintptr
	tools   []displayTip
	strings []*uint16
}

// Runs only on the window thread. Avoid restarting the hover timer on every paint.
func syncDisplayTips(owner uintptr, items []barItem) {
	var tips []displayTip
	for _, item := range items {
		if item.display != nil {
			tips = append(tips, displayTip{item.rect, item.display.tooltip()})
		} else if item.id == barHitExtend {
			tips = append(tips, displayTip{item.rect, Localized("添加无线副屏", "Add wireless display")})
		} else if item.id == barHitDisplay {
			tips = append(tips, displayTip{item.rect, Localized("选择显示器或在新窗口打开", "Select a display or open in a new window")})
		}
	}
	if slices.Equal(tips, displayTips.tools) {
		return
	}
	if displayTips.hwnd == 0 {
		windows.NewLazySystemDLL("comctl32.dll").NewProc("InitCommonControls").Call()
		class, _ := syscall.UTF16PtrFromString("tooltips_class32")
		displayTips.hwnd, _, _ = procCreateWindowExW.Call(wsExTopmost, uintptr(unsafe.Pointer(class)), 0, 0x80000003, 0, 0, 0, 0, owner, 0, 0, 0)
		if displayTips.hwnd == 0 {
			return
		}
	}
	const (
		ttmAddToolW = 0x400 + 50
		ttmDelToolW = 0x400 + 51
		ttfSubclass = 0x10
	)
	info := winToolInfo{size: uint32(unsafe.Sizeof(winToolInfo{})), owner: owner, flags: ttfSubclass}
	for i := range displayTips.tools {
		info.id = uintptr(i + 1)
		procSendMessageW.Call(displayTips.hwnd, ttmDelToolW, 0, uintptr(unsafe.Pointer(&info)))
	}
	displayTips.tools = tips
	displayTips.strings = nil
	for i, t := range tips {
		info.id = uintptr(i + 1)
		info.rect = t.rect
		info.text, _ = syscall.UTF16PtrFromString(t.text)
		displayTips.strings = append(displayTips.strings, info.text)
		procSendMessageW.Call(displayTips.hwnd, ttmAddToolW, 0, uintptr(unsafe.Pointer(&info)))
	}
}
