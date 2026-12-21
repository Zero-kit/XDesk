//go:build darwin && cgo

package hostagent

/*
#include <mach/mach.h>
#include <sys/sysctl.h>

static int xdesk_mac_cpu_ticks(unsigned long long *user, unsigned long long *sys, unsigned long long *idle, unsigned long long *nice) {
	host_cpu_load_info_data_t cpu;
	mach_msg_type_number_t count = HOST_CPU_LOAD_INFO_COUNT;
	if (host_statistics(mach_host_self(), HOST_CPU_LOAD_INFO, (host_info_t)&cpu, &count) != KERN_SUCCESS) {
		return -1;
	}
	*user = cpu.cpu_ticks[CPU_STATE_USER];
	*sys  = cpu.cpu_ticks[CPU_STATE_SYSTEM];
	*idle = cpu.cpu_ticks[CPU_STATE_IDLE];
	*nice = cpu.cpu_ticks[CPU_STATE_NICE];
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

var (
	macCPUMu    sync.Mutex
	macPrevTot  uint64
	macPrevIdle uint64
	macHasPrev  bool
)

func CollectSystemMetrics() (cpuPercent, memPercent int) {
	memPercent = int(C.xdesk_mac_mem_percent())
	var u, s, i, n C.ulonglong
	if C.xdesk_mac_cpu_ticks(&u, &s, &i, &n) != 0 {
		return -1, memPercent
	}
	tot := uint64(u) + uint64(s) + uint64(i) + uint64(n)
	idle := uint64(i)

	macCPUMu.Lock()
	defer macCPUMu.Unlock()
	if !macHasPrev {
		macPrevTot = tot
		macPrevIdle = idle
		macHasPrev = true
		return -1, memPercent
	}
	dt := tot - macPrevTot
	di := idle - macPrevIdle
	macPrevTot = tot
	macPrevIdle = idle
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
