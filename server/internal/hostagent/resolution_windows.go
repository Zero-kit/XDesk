//go:build windows

package hostagent

import (
	"fmt"
	"log"
	"math"
	"sync"
	"syscall"
	"unsafe"
)

const (
	enumCurrentSettings = ^uint32(0) // 0xFFFFFFFF
	dmPelsWidth         = 0x00080000
	dmPelsHeight        = 0x00100000
	dmDisplayFrequency  = 0x00400000
)

var (
	resUser32                  = syscall.NewLazyDLL("user32.dll")
	procEnumDisplaySettingsW   = resUser32.NewProc("EnumDisplaySettingsW")
	procChangeDisplaySettingsW = resUser32.NewProc("ChangeDisplaySettingsExW")
	procResEnumDisplayMonitors = resUser32.NewProc("EnumDisplayMonitors")
	procResGetMonitorInfoW     = resUser32.NewProc("GetMonitorInfoW")

	resMu         sync.Mutex
	savedDevModes = map[string]winDevModeW{}
)

// winDevModeW matches DEVMODEW (220 bytes on Windows).
type winDevModeW struct {
	DeviceName       [32]uint16
	SpecVersion      uint16
	DriverVersion    uint16
	Size             uint16
	DriverExtra      uint16
	Fields           uint32
	PosX             int32
	PosY             int32
	DisplayOrient    uint32
	DisplayFixedOut  uint32
	Color            int16
	Duplex           int16
	YResolution      int16
	TTOption         int16
	Collate          int16
	FormName         [32]uint16
	LogPixels        uint16
	BitsPerPel       uint32
	PelsWidth        uint32
	PelsHeight       uint32
	DisplayFlags     uint32
	DisplayFrequency uint32
	ICMMethod        uint32
	ICMIntent        uint32
	MediaType        uint32
	DitherType       uint32
	Reserved1        uint32
	Reserved2        uint32
	PanningWidth     uint32
	PanningHeight    uint32
}

func monitorDeviceNameForID(displayID uint32) string {
	mons := listWinMonitors()
	for _, m := range mons {
		if displayID == 0 && m.isMain {
			return m.devName
		}
		if m.id == displayID {
			return m.devName
		}
	}
	if len(mons) > 0 {
		return mons[0].devName
	}
	return ""
}

type winMonName struct {
	id      uint32
	isMain  bool
	devName string
}

type winMonitorInfoExW struct {
	Size    uint32
	Monitor [4]int32
	Work    [4]int32
	Flags   uint32
	Device  [32]uint16
}

func listWinMonitors() []winMonName {
	var out []winMonName
	var idx uint32
	cb := syscall.NewCallback(func(hMon, _, _, _ uintptr) uintptr {
		idx++
		var mi winMonitorInfoExW
		mi.Size = uint32(unsafe.Sizeof(mi))
		if r, _, _ := procResGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r != 0 {
			out = append(out, winMonName{
				id:      idx,
				isMain:  (mi.Flags & 1) != 0,
				devName: syscall.UTF16ToString(mi.Device[:]),
			})
		}
		return 1
	})
	procResEnumDisplayMonitors.Call(0, 0, cb, 0)
	return out
}

// MatchDisplayResolution switches the active Windows display to the hardware-supported
// mode that best matches the controller's aspect ratio and resolution, saving the original
// mode so RestoreDisplayResolutions() can restore it on disconnect.
func MatchDisplayResolution(displayID uint32, targetW, targetH int) (int, int, error) {
	if targetW < 640 || targetH < 480 {
		return 0, 0, fmt.Errorf("无效的目标分辨率 %dx%d", targetW, targetH)
	}
	devName := monitorDeviceNameForID(displayID)
	if devName == "" {
		return 0, 0, fmt.Errorf("未找到目标显示器")
	}
	devPtr, _ := syscall.UTF16PtrFromString(devName)

	var cur winDevModeW
	cur.Size = uint16(unsafe.Sizeof(cur))
	if r, _, _ := procEnumDisplaySettingsW.Call(uintptr(unsafe.Pointer(devPtr)), uintptr(enumCurrentSettings), uintptr(unsafe.Pointer(&cur))); r == 0 {
		return 0, 0, fmt.Errorf("无法读取当前显示模式")
	}

	targetRatio := float64(targetW) / float64(targetH)
	var best winDevModeW
	bestScore := math.MaxFloat64
	found := false

	for modeIdx := uint32(0); modeIdx < 2048; modeIdx++ {
		var dm winDevModeW
		dm.Size = uint16(unsafe.Sizeof(dm))
		r, _, _ := procEnumDisplaySettingsW.Call(uintptr(unsafe.Pointer(devPtr)), uintptr(modeIdx), uintptr(unsafe.Pointer(&dm)))
		if r == 0 {
			break
		}
		if dm.PelsWidth < 1024 || dm.PelsHeight < 600 || dm.BitsPerPel < 32 {
			continue
		}
		ratio := float64(dm.PelsWidth) / float64(dm.PelsHeight)
		ratioDiff := math.Abs(ratio - targetRatio)
		sizeDiff := math.Abs(float64(dm.PelsWidth)-float64(targetW))/float64(targetW) +
			math.Abs(float64(dm.PelsHeight)-float64(targetH))/float64(targetH)
		// Prefer matching aspect ratio strongly, then closest size, then higher refresh rate.
		hzBonus := -math.Min(float64(dm.DisplayFrequency), 240.0) * 0.0005
		score := ratioDiff*10.0 + sizeDiff + hzBonus
		if score < bestScore {
			bestScore = score
			best = dm
			found = true
		}
	}
	if !found {
		return 0, 0, fmt.Errorf("未找到匹配的显示模式")
	}
	if best.PelsWidth == cur.PelsWidth && best.PelsHeight == cur.PelsHeight {
		return int(cur.PelsWidth), int(cur.PelsHeight), nil
	}

	resMu.Lock()
	if _, exists := savedDevModes[devName]; !exists {
		savedDevModes[devName] = cur
	}
	resMu.Unlock()

	best.Fields = dmPelsWidth | dmPelsHeight | dmDisplayFrequency
	ret, _, _ := procChangeDisplaySettingsW.Call(uintptr(unsafe.Pointer(devPtr)), uintptr(unsafe.Pointer(&best)), 0, 0, 0)
	if int32(ret) != 0 {
		return 0, 0, fmt.Errorf("切换分辨率失败 (code=%d)", int32(ret))
	}
	log.Printf("[display] matched %s to %dx%d@%dHz (was %dx%d@%dHz)", devName, best.PelsWidth, best.PelsHeight, best.DisplayFrequency, cur.PelsWidth, cur.PelsHeight, cur.DisplayFrequency)
	return int(best.PelsWidth), int(best.PelsHeight), nil
}

// RestoreDisplayResolutions restores all monitors changed by MatchDisplayResolution.
func RestoreDisplayResolutions() (bool, error) {
	resMu.Lock()
	if len(savedDevModes) == 0 {
		resMu.Unlock()
		return false, nil
	}
	toRestore := make(map[string]winDevModeW, len(savedDevModes))
	for k, v := range savedDevModes {
		toRestore[k] = v
	}
	savedDevModes = map[string]winDevModeW{}
	resMu.Unlock()

	var lastErr error
	for devName, orig := range toRestore {
		devPtr, _ := syscall.UTF16PtrFromString(devName)
		orig.Fields = dmPelsWidth | dmPelsHeight | dmDisplayFrequency
		ret, _, _ := procChangeDisplaySettingsW.Call(uintptr(unsafe.Pointer(devPtr)), uintptr(unsafe.Pointer(&orig)), 0, 0, 0)
		if int32(ret) != 0 {
			lastErr = fmt.Errorf("还原 %s 分辨率失败 (code=%d)", devName, int32(ret))
		} else {
			log.Printf("[display] restored %s to %dx%d@%dHz", devName, orig.PelsWidth, orig.PelsHeight, orig.DisplayFrequency)
		}
	}
	return true, lastErr
}
