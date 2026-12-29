//go:build darwin && cgo

package hostagent

/*
#include <mach/mach.h>
#include <sys/sysctl.h>

static int xdesk_mac_cpu_ticks(natural_t ticks[CPU_STATE_MAX]) {
	host_cpu_load_info_data_t cpu;
	mach_msg_type_number_t count = HOST_CPU_LOAD_INFO_COUNT;
	if (host_statistics(mach_host_self(), HOST_CPU_LOAD_INFO, (host_info_t)&cpu, &count) != KERN_SUCCESS) {
		return -1;
	}
	for (int state = 0; state < CPU_STATE_MAX; state++) {
		ticks[state] = cpu.cpu_ticks[state];
	}
	return 0;
}

static int xdesk_mac_mem_percent(void) {
	uint64_t total = 0;
	size_t sz = sizeof(total);
	if (sysctlbyname("hw.memsize", &total, &sz, NULL, 0) != 0 || total == 0) {
		return -1;
	}
	vm_size_t pageSize = 0;
	if (host_page_size(mach_host_self(), &pageSize) != KERN_SUCCESS || !pageSize) return -1;
	vm_statistics64_data_t vm;
	mach_msg_type_number_t count = HOST_VM_INFO64_COUNT;
	if (host_statistics64(mach_host_self(), HOST_VM_INFO64, (host_info64_t)&vm, &count) != KERN_SUCCESS) {
		return -1;
	}
	uint64_t used = ((uint64_t)vm.active_count + (uint64_t)vm.wire_count + (uint64_t)vm.compressor_page_count) * (uint64_t)pageSize;
	if (used >= total) return 100;
	return (int)((used * 100) / total);
}
*/
import "C"

import "sync"

type macCPUTicks [C.CPU_STATE_MAX]C.natural_t

var (
	macCPUMu   sync.Mutex
	macPrevCPU macCPUTicks
	macHasPrev bool
)

func macCPUUsage(previous, current macCPUTicks) int {
	// Mach's per-state ticks are 32-bit. Subtract before widening so each
	// state independently wraps correctly.
	var total, idle uint64
	for state, tick := range current {
		delta := uint64(uint32(tick) - uint32(previous[state]))
		if state == C.CPU_STATE_IDLE {
			idle = delta
		}
		total += delta
	}
	if total == 0 {
		return -1
	}
	return int((total - idle) * 100 / total)
}

func CollectSystemMetrics() (cpuPercent, memPercent int) {
	memPercent = int(C.xdesk_mac_mem_percent())
	macCPUMu.Lock()
	defer macCPUMu.Unlock()
	var current macCPUTicks
	if C.xdesk_mac_cpu_ticks(&current[0]) != 0 {
		return -1, memPercent
	}
	cpuPercent = -1
	if macHasPrev {
		cpuPercent = macCPUUsage(macPrevCPU, current)
	}
	macPrevCPU = current
	macHasPrev = true
	return cpuPercent, memPercent
}
