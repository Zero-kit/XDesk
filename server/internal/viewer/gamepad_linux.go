//go:build linux && !android && cgo

package viewer

/*
#include "ui_linux.h"
*/
import "C"

// On Linux, SDL_GameController polling runs directly inside the SDL2 main loop in ui_linux.c.
func (s *Session) gamepadLoop() {}

//export xdeskLinuxDetachGamepad
func xdeskLinuxDetachGamepad(index C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil && index >= 0 && index < 4 {
		s.routed().detachGamepad(int(index))
		s.SendGamepadState(int(index), 0, 0, 0, 0, 0, 0, 0)
	}
}

//export xdeskLinuxOnGamepad
func xdeskLinuxOnGamepad(index C.int, buttons C.uint16_t, lt, rt C.uint8_t, lx, ly, rx, ry C.int16_t) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SendGamepadState(int(index), uint16(buttons), uint8(lt), uint8(rt), int16(lx), int16(ly), int16(rx), int16(ry))
	}
}

func SetNativeGamepadRumble(index int, large, small uint8) {
	if index < 0 || index > 3 {
		return
	}
	C.xdesk_linux_gamepad_rumble(C.int(index), C.uint8_t(large), C.uint8_t(small))
}
