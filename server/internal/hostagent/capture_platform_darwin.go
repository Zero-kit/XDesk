//go:build darwin && cgo

package hostagent

import "xdesk/server/internal/hostagent/capture"

func RunWithDisplayEvents(run func())        { capture.RunWithDisplayEvents(run) }
func ListDisplays() []DisplayInfo            { return capture.ListDisplays() }
func displaySnapshot() ([]DisplayInfo, bool) { return capture.DisplaySnapshot() }
func displayGPU() string                     { return capture.DisplayGPU() }
func PrimaryRefreshRate() int                { return capture.PrimaryRefreshRate() }
func CurrentCursorShape() string             { return capture.CurrentCursorShape() }
func displayEpoch() uint64                   { return capture.DisplayEpoch() }
func displayEvents() func()                  { return capture.DisplayEvents() }
func SetVirtualDisplay(enabled bool, w, h, hz int) uint32 {
	return capture.SetVirtualDisplay(enabled, w, h, hz)
}
