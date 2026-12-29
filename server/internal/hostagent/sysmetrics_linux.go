//go:build linux

package hostagent

import (
	"math/bits"
	"os"
	"strconv"
	"strings"
	"sync"
)

var (
	linuxCPUMu   sync.Mutex
	linuxPrevCPU linuxCPUTime
	linuxHasPrev bool
)

func linuxMemoryUsage() (memPercent int, availableKiB uint64) {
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
			availableKiB = avail
		}
	}

	return
}

type linuxCPUTime struct {
	total, idle, iowait uint64
}

// Read an independent sample. Short admission checks must never replace
// the baseline used by the periodic device heartbeat.
func readLinuxCPUTime() (linuxCPUTime, bool) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return linuxCPUTime{}, false
	}
	firstLine, _, _ := strings.Cut(string(raw), "\n")
	fields := strings.Fields(firstLine)
	if len(fields) < 5 || fields[0] != "cpu" {
		return linuxCPUTime{}, false
	}
	var sample linuxCPUTime
	for i := 1; i < len(fields) && i <= 8; i++ {
		v, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			return linuxCPUTime{}, false
		}
		sample.total += v
		switch i {
		case 4:
			sample.idle = v
		case 5:
			sample.iowait = v
		}
	}

	return sample, true
}

func linuxCPUUsage(previous, current linuxCPUTime) int {
	// CPU counters may decrease after a topology change. Linux also
	// allows iowait to go backwards, so skip that interval.
	if current.total <= previous.total || current.idle < previous.idle || current.iowait < previous.iowait {
		return -1
	}
	total := current.total - previous.total
	idle, iowait := current.idle-previous.idle, current.iowait-previous.iowait
	if idle > total || iowait > total-idle {
		return -1
	}
	high, low := bits.Mul64(total-idle-iowait, 100)
	percent, _ := bits.Div64(high, low, total)
	return int(percent)
}

func CollectSystemMetrics() (cpuPercent, memPercent int) {
	memPercent, _ = linuxMemoryUsage()
	linuxCPUMu.Lock()
	defer linuxCPUMu.Unlock()
	current, ok := readLinuxCPUTime()
	if !ok {
		return -1, memPercent
	}
	cpuPercent = -1
	if linuxHasPrev {
		cpuPercent = linuxCPUUsage(linuxPrevCPU, current)
	}
	linuxPrevCPU = current
	linuxHasPrev = true
	return cpuPercent, memPercent
}
