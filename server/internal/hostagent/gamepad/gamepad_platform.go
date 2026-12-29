//go:build windows || linux

package gamepad

import "xdesk/server/internal/stream"

type platformPad struct {
	index   int
	release func(int)
}

func (p platformPad) Write(s stream.GamepadState) string {
	return injectGamepadState(p.index, s.Buttons, s.LT, s.RT, s.LX, s.LY, s.RX, s.RY)
}
func (p platformPad) Close() { p.release(p.index) }
