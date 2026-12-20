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
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, avail uint64
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			switch fields[0] {
			case "MemTotal:":
				total, _ = strconv.ParseUint(fields[1], 10, 64)
			case "MemAvailable:":
				avail, _ = strconv.ParseUint(fields[1], 10, 64)
			}
		}
		if total > 0 && avail <= total {
			memPercent = int(((total - avail) * 100) / total)
		}
	}

	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, memPercent
	}
	firstLine, _, _ := strings.Cut(string(raw), "\n")
	fields := strings.Fields(firstLine)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, memPercent
	}
	var total, idle uint64
	for i := 1; i < len(fields); i++ {
		v, _ := strconv.ParseUint(fields[i], 10, 64)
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
		return 0, memPercent
	}
	dt := total - linuxPrevTot
	di := idle - linuxPrevIdle
	linuxPrevTot = total
	linuxPrevIdle = idle
	if dt == 0 || di >= dt {
		return 0, memPercent
	}
	cpuPercent = int(((dt - di) * 100) / dt)
	if cpuPercent < 0 {
		cpuPercent = 0
	} else if cpuPercent > 100 {
		cpuPercent = 100
	}
	return cpuPercent, memPercent
}
