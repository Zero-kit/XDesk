package hostagent

import (
	"math"
	"testing"
)

func TestLinuxCPUUsageCounterReset(t *testing.T) {
	previous := linuxCPUTime{total: 200, idle: 120, iowait: 20}
	for _, current := range []linuxCPUTime{
		{total: 190, idle: 120, iowait: 20},
		{total: 290, idle: 119, iowait: 20},
		{total: 290, idle: 130, iowait: 19},
		{total: 210, idle: 128, iowait: 23},
	} {
		if got := linuxCPUUsage(previous, current); got != -1 {
			t.Errorf("CPU after counters reset to %+v = %d, want -1", current, got)
		}
	}
	if got := linuxCPUUsage(previous, linuxCPUTime{total: 290, idle: 160, iowait: 24}); got != 51 {
		t.Errorf("normal CPU = %d%%, want 51%%", got)
	}
	if got := linuxCPUUsage(linuxCPUTime{}, linuxCPUTime{total: math.MaxUint64}); got != 100 {
		t.Errorf("CPU with large delta = %d%%, want 100%%", got)
	}
}
