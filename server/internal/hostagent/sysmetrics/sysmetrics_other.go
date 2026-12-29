//go:build !windows && !linux && !(darwin && cgo)

package sysmetrics

func Collect() (cpuPercent, memPercent int) {
	return -1, -1
}
