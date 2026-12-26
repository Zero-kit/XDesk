//go:build darwin && cgo

package viewer

/*
#include <stdint.h>
int xdesk_darwin_poll_gamepad(
	int index,
	uint16_t *buttons,
	uint8_t *lt,
	uint8_t *rt,
	int16_t *lx,
	int16_t *ly,
	int16_t *rx,
	int16_t *ry
);
void xdesk_darwin_gamepad_rumble(int index, uint8_t large, uint8_t small);
*/
import "C"

import "time"

type darwinGamepadState struct {
	buttons uint16
	lt, rt  uint8
	lx, ly  int16
	rx, ry  int16
}

func (s *Session) gamepadLoop() {
	ticker := time.NewTicker(8 * time.Millisecond)
	defer ticker.Stop()

	var connected [4]bool
	var route *Session
	var last [4]darwinGamepadState

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			active := s.routed()
			if s.gamepadBlurred.Load() || !active.connected.Load() || active.hidden.Load() || active.ViewOnly() {
				route = nil
				continue
			}
			resync := active != route
			route = active
			for i := 0; i < 4; i++ {
				var b C.uint16_t
				var lt, rt C.uint8_t
				var lx, ly, rx, ry C.int16_t
				ok := C.xdesk_darwin_poll_gamepad(C.int(i), &b, &lt, &rt, &lx, &ly, &rx, &ry)
				if ok == 0 {
					if connected[i] {
						connected[i] = false
						last[i] = darwinGamepadState{}
						active.detachGamepad(i)
						s.SendGamepadState(i, 0, 0, 0, 0, 0, 0, 0)
					}
					continue
				}
				cur := darwinGamepadState{
					buttons: uint16(b),
					lt:      uint8(lt),
					rt:      uint8(rt),
					lx:      int16(lx),
					ly:      int16(ly),
					rx:      int16(rx),
					ry:      int16(ry),
				}
				if resync || !connected[i] || cur != last[i] {
					connected[i] = true
					last[i] = cur
					s.SendGamepadState(i, cur.buttons, cur.lt, cur.rt, cur.lx, cur.ly, cur.rx, cur.ry)
				}
			}
		}
	}
}

func SetNativeGamepadRumble(index int, large, small uint8) {
	if index < 0 || index > 3 {
		return
	}
	C.xdesk_darwin_gamepad_rumble(C.int(index), C.uint8_t(large), C.uint8_t(small))
}
