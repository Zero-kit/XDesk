//go:build darwin && cgo

package sysmetrics

import "testing"

func TestMacCPUUsageAfterTickWrap(t *testing.T) {
	// Mach orders the states as user, system, idle, nice.
	previous := macCPUTicks{0xfffffffa, 22, 0xfffffff0, 1}
	current := macCPUTicks{14, 32, 54, 1}
	if got := macCPUUsage(previous, current); got != 30 {
		t.Fatalf("CPU after user and idle wrap = %d%%, want 30%%", got)
	}
	if got := macCPUUsage(current, current); got != -1 {
		t.Fatalf("CPU with no elapsed ticks = %d, want -1", got)
	}
}
