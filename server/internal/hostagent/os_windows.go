//go:build windows

package hostagent

import (
	"context"
	"syscall"
	"time"
	"unsafe"

	"xdesk/server/internal/hostagent/winservice"
)

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	gdi32                        = syscall.NewLazyDLL("gdi32.dll")
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procGetCursorInfo            = user32.NewProc("GetCursorInfo")
	procGetClipCursor            = user32.NewProc("GetClipCursor")
	procClipCursor               = user32.NewProc("ClipCursor")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowRect            = user32.NewProc("GetWindowRect")
	procIsHungAppWindow          = user32.NewProc("IsHungAppWindow")
	procGetIconInfo              = user32.NewProc("GetIconInfo")
	procSendInput                = user32.NewProc("SendInput")
	procMapVirtualKeyW           = user32.NewProc("MapVirtualKeyW")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procEnumDisplaySettings      = user32.NewProc("EnumDisplaySettingsW")
	procLoadCursorW              = user32.NewProc("LoadCursorW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procOpenClipboard            = user32.NewProc("OpenClipboard")
	procCloseClipboard           = user32.NewProc("CloseClipboard")
	procEmptyClipboard           = user32.NewProc("EmptyClipboard")
	procGetClipboardData         = user32.NewProc("GetClipboardData")
	procSetClipboardData         = user32.NewProc("SetClipboardData")
	procRegisterClipboardFormatW = user32.NewProc("RegisterClipboardFormatW")
	procCreateCompatibleDC       = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC                 = gdi32.NewProc("DeleteDC")
	procDeleteObject             = gdi32.NewProc("DeleteObject")
	procGetObjectW               = gdi32.NewProc("GetObjectW")
	procGetDIBits                = gdi32.NewProc("GetDIBits")
	procGlobalSize               = kernel32.NewProc("GlobalSize")
	procGlobalAlloc              = kernel32.NewProc("GlobalAlloc")
	procGlobalFree               = kernel32.NewProc("GlobalFree")
	procGlobalLock               = kernel32.NewProc("GlobalLock")
	procGlobalUnlock             = kernel32.NewProc("GlobalUnlock")
)

func LockWorkstation() error {
	locked, err := winservice.RequestSessionLock()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return verifySessionLock(ctx, locked)
}

type devModeW struct {
	DmDeviceName         [32]uint16
	DmSpecVersion        uint16
	DmDriverVersion      uint16
	DmSize               uint16
	DmDriverExtra        uint16
	DmFields             uint32
	DmPositionX          int32
	DmPositionY          int32
	DmDisplayOrientation uint32
	DmDisplayFixedOutput uint32
	DmColor              int16
	DmDuplex             int16
	DmYResolution        int16
	DmTTOption           int16
	DmCollate            int16
	DmFormName           [32]uint16
	DmLogPixels          uint16
	DmBitsPerPel         uint32
	DmPelsWidth          uint32
	DmPelsHeight         uint32
	DmDisplayFlags       uint32
	DmDisplayFrequency   uint32
	DmICMMethod          uint32
	DmICMIntent          uint32
	DmMediaType          uint32
	DmDitherType         uint32
	DmReserved1          uint32
	DmReserved2          uint32
	DmPanningWidth       uint32
	DmPanningHeight      uint32
}

type point struct {
	X int32
	Y int32
}

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type cursorInfo struct {
	CbSize      uint32
	Flags       uint32
	HCursor     uintptr
	PtScreenPos point
}

// EnumDisplayDevices reports the display adapter, which can differ from the
// encoding GPU on a hybrid notebook.
func displayGPU() string {
	enum := user32.NewProc("EnumDisplayDevicesW")
	var d struct {
		Size        uint32
		Name        [32]uint16
		Description [128]uint16
		Flags       uint32
		ID, Key     [128]uint16
	}
	for i := uintptr(0); ; i++ {
		d.Size = uint32(unsafe.Sizeof(d))
		if ok, _, _ := enum.Call(0, i, uintptr(unsafe.Pointer(&d)), 0); ok == 0 {
			return ""
		}
		if d.Flags&4 != 0 {
			return syscall.UTF16ToString(d.Description[:])
		}
	}
}

func PrimaryScreenInfo() (int, int) {
	w, _, _ := procGetSystemMetrics.Call(0)
	h, _, _ := procGetSystemMetrics.Call(1)
	if w == 0 || h == 0 {
		return 0, 0
	}
	return int(w), int(h)
}

func PrimaryRefreshRate() int {
	var dm devModeW
	dm.DmSize = uint16(unsafe.Sizeof(dm))
	const enumCurrentSettings = ^uintptr(0) // (DWORD)-1
	r, _, _ := procEnumDisplaySettings.Call(0, enumCurrentSettings, uintptr(unsafe.Pointer(&dm)))
	if r != 0 && dm.DmDisplayFrequency >= 30 && dm.DmDisplayFrequency <= 500 {
		return int(dm.DmDisplayFrequency)
	}
	return 0
}
