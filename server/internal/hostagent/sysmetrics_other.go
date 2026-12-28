//go:build !windows && !linux && !(darwin && cgo)

package hostagent

func CollectSystemMetrics() (cpuPercent, memPercent int) {
	return -1, -1
}
