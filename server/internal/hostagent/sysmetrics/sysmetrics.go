// Package sysmetrics samples host utilization and capture admission headroom.
package sysmetrics

// Percent preserves valid zero readings and omits unavailable samples.
func Percent(n int) *int {
	if n < 0 || n > 100 {
		return nil
	}
	return &n
}
