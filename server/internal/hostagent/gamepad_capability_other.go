//go:build !darwin || !cgo

package hostagent

import "xdesk/server/internal/hostagent/gamepad"

// VirtualGamepadEntitled only describes macOS IOHIDUserDevice authorization.
func VirtualGamepadEntitled() bool { return false }

func (a *Agent) openGamepad(_ *gamepad.Client, index int) (gamepad.Device, string) {
	return a.gamepads.OpenDevice(index)
}
