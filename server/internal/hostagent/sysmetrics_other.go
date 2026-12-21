//go:build !darwin && !windows && !linux

package hostagent

func CollectSystemMetrics() (cpuPercent, memPercent int) {
	return -1, -1
}
