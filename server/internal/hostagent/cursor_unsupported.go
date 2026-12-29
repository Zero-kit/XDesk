//go:build !linux && !windows && !(darwin && cgo)

package hostagent

import hostinput "xdesk/server/internal/hostagent/input"

type cursorSampler struct{}

func (*cursorSampler) close() {}
func (*cursorSampler) read(uint32, string) (hostinput.Observation, bool) {
	return hostinput.Observation{}, false
}

func injectMouseOnDisplay(uint32, float64, float64) {}
func InjectMouseRelative(int, int)                  {}
func InjectMouseWheelXY(int, int)                   {}
func InjectMouseButton(int, bool)                   {}
func InjectKey(uint16, bool)                        {}
