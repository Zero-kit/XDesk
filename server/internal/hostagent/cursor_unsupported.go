//go:build !linux && !windows && !(darwin && cgo)

package hostagent

type cursorSampler struct{}

func (*cursorSampler) close() {}
func (*cursorSampler) read(uint32, string) (cursorObservation, bool) {
	return cursorObservation{}, false
}

func injectMouseOnDisplay(uint32, float64, float64) {}
func InjectMouseRelative(int, int)                  {}
func InjectMouseWheelXY(int, int)                   {}
func InjectMouseButton(int, bool)                   {}
func InjectKey(uint16, bool)                        {}
