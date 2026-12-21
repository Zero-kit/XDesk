//go:build linux

package hostagent

import (
	"os"
	"strconv"
	"strings"
	"sync"
)

var (
	linuxCPUMu    sync.Mutex
	linuxPrevTot  uint64
	linuxPrevIdle uint64
	linuxHasPrev  bool
)

func CollectSystemMetrics() (cpuPercent, memPercent int) {
	memPercent = -1
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, avail uint64
		var hasAvailable bool
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			switch fields[0] {
			case "MemTotal:":
				total, _ = strconv.ParseUint(fields[1], 10, 64)
			case "MemAvailable:":
				var err error
				avail, err = strconv.ParseUint(fields[1], 10, 64)
				hasAvailable = err == nil
			}
		}
		if hasAvailable && total > 0 && avail <= total {
			memPercent = int(((total - avail) * 100) / total)
		}
	}

	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return -1, memPercent
	}
	firstLine, _, _ := strings.Cut(string(raw), "\n")
	fields := strings.Fields(firstLine)
	if len(fields) < 5 || fields[0] != "cpu" {
		return -1, memPercent
	}
	var total, idle uint64
	for i := 1; i < len(fields) && i <= 8; i++ {
		v, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			return -1, memPercent
		}
		total += v
		if i == 4 || i == 5 { // idle + iowait
			idle += v
		}
	}

	linuxCPUMu.Lock()
	defer linuxCPUMu.Unlock()
	if !linuxHasPrev {
		linuxPrevTot = total
		linuxPrevIdle = idle
		linuxHasPrev = true
		return -1, memPercent
	}
	dt := total - linuxPrevTot
	di := idle - linuxPrevIdle
	linuxPrevTot = total
	linuxPrevIdle = idle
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
