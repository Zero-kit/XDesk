//go:build darwin && cgo

package gamepad

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework GameController -framework CoreHaptics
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

import "xdesk/server/internal/stream"

func NativeReader() Reader {
	return func(i int) (stream.GamepadState, bool) {
		gp := stream.GamepadState{Index: i}
		ok := C.xdesk_darwin_poll_gamepad(C.int(i), (*C.uint16_t)(&gp.Buttons),
			(*C.uint8_t)(&gp.LT), (*C.uint8_t)(&gp.RT),
			(*C.int16_t)(&gp.LX), (*C.int16_t)(&gp.LY),
			(*C.int16_t)(&gp.RX), (*C.int16_t)(&gp.RY))
		return gp, ok != 0
	}
}

func Rumble(index int, large, small uint8) {
	if index < 0 || index > 3 {
		return
	}
	C.xdesk_darwin_gamepad_rumble(C.int(index), C.uint8_t(large), C.uint8_t(small))
}
