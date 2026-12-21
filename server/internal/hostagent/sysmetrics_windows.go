//go:build windows

package hostagent

import (
	"sync"
	"syscall"
	"unsafe"
)

var (
	metricsKernel32          = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemTimes       = metricsKernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = metricsKernel32.NewProc("GlobalMemoryStatusEx")
	winCPUMu                 sync.Mutex
	winPrevIdle              uint64
	winPrevTotal             uint64
	winHasPrevCPU            bool
)

type winFileTime struct {
	Low  uint32
	High uint32
}

func (ft winFileTime) u64() uint64 {
	return (uint64(ft.High) << 32) | uint64(ft.Low)
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func CollectSystemMetrics() (cpuPercent, memPercent int) {
	memPercent = -1
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r1, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r1 != 0 {
		memPercent = int(ms.MemoryLoad)
		if memPercent > 100 {
			memPercent = 100
		}
	}

	var idle, kernel, user winFileTime
	r1, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if r1 == 0 {
		return -1, memPercent
	}
	idleU := idle.u64()
	totalU := kernel.u64() + user.u64()

	winCPUMu.Lock()
	defer winCPUMu.Unlock()
	if !winHasPrevCPU {
		winPrevIdle = idleU
		winPrevTotal = totalU
		winHasPrevCPU = true
		return -1, memPercent
	}
	dt := totalU - winPrevTotal
	di := idleU - winPrevIdle
	winPrevIdle = idleU
	winPrevTotal = totalU
	if dt == 0 || di > dt {
		return -1, memPercent
	}
	cpuPercent = int(((dt - di) * 100) / dt)
	if cpuPercent < 0 {
		cpuPercent = 0
	} else if cpuPercent > 100 {
		cpuPercent = 100
	}
	return cpuPercent, memPercent
}
