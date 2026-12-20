//go:build windows

package hostagent

import (
	"hash/crc32"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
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
	procLockWorkStation          = user32.NewProc("LockWorkStation")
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

func LockWorkstation() {
	if lockActiveUserWorkstation() {
		return
	}
	_, _, _ = procLockWorkStation.Call()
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

// PrimaryDisplayOrientation returns Windows DMDO_* orientation (0=0, 1=90, 2=180, 3=270).
func PrimaryDisplayOrientation() uint32 {
	var dm devModeW
	dm.DmSize = uint16(unsafe.Sizeof(dm))
	const enumCurrentSettings = ^uintptr(0) // (DWORD)-1
	r, _, _ := procEnumDisplaySettings.Call(0, enumCurrentSettings, uintptr(unsafe.Pointer(&dm)))
	if r != 0 {
		return dm.DmDisplayOrientation
	}
	return 0
}

var (
	winVDDMu    sync.Mutex
	winVDDAdded bool
)

func findWindowsVirtualDisplayID() uint32 {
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
			return 0
		}
		// DISPLAY_DEVICE_ATTACHED_TO_DESKTOP = 0x1
		if d.Flags&1 == 0 {
			continue
		}
		desc := strings.ToLower(syscall.UTF16ToString(d.Description[:]))
		if strings.Contains(desc, "virtual display") ||
			strings.Contains(desc, "mttvdd") ||
			strings.Contains(desc, "sudovda") ||
			strings.Contains(desc, "iddsample") ||
			strings.Contains(desc, "parsec virtual") ||
			strings.Contains(desc, "rustdesk") {
			name := syscall.UTF16ToString(d.Name[:])
			id := crc32.ChecksumIEEE([]byte(name))
			if id == 0 {
				id = 1
			}
			return id
		}
	}
}

func sendVDDPipeCommand(cmd string) bool {
	pipeName, err := syscall.UTF16PtrFromString(`\\.\pipe\MTTVirtualDisplayPipe`)
	if err != nil {
		return false
	}
	h, err := syscall.CreateFile(
		pipeName,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, nil, syscall.OPEN_EXISTING, 0, 0,
	)
	if err != nil || h == syscall.InvalidHandle {
		return false
	}
	defer syscall.CloseHandle(h)
	var written uint32
	err = syscall.WriteFile(h, []byte(cmd), &written, nil)
	return err == nil && written > 0
}

// SetVirtualDisplay detects an installed Windows Virtual Display Driver (VDD / SudoVDA / IddSample)
// and optionally attaches/removes a virtual monitor via the MTTVirtualDisplayPipe named pipe.
func SetVirtualDisplay(enabled bool, _, _, _ int) uint32 {
	winVDDMu.Lock()
	defer winVDDMu.Unlock()
	if !enabled {
		if winVDDAdded {
			_ = sendVDDPipeCommand("REMOVE\n")
			winVDDAdded = false
		}
		return 0
	}
	if id := findWindowsVirtualDisplayID(); id != 0 {
		return id
	}
	if sendVDDPipeCommand("ADD\n") {
		winVDDAdded = true
		for i := 0; i < 15; i++ {
			time.Sleep(100 * time.Millisecond)
			if id := findWindowsVirtualDisplayID(); id != 0 {
				return id
			}
		}
	}
	return 0
}
