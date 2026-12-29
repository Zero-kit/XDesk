//go:build windows || (darwin && cgo)

package viewer

import "xdesk/server/internal/viewer/gamepad"

func (s *Session) gamepadLoop() {
	if read := gamepad.NativeReader(); read != nil {
		s.pollGamepads(read)
	}
}

func SetNativeGamepadRumble(index int, large, small uint8) {
	gamepad.Rumble(index, large, small)
}
