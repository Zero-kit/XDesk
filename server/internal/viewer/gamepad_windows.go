//go:build windows

package viewer

import (
	"sync"
	"syscall"
	"unsafe"

	"xdesk/server/internal/stream"
)

type xinputGamepad struct {
	Buttons      uint16
	LeftTrigger  uint8
	RightTrigger uint8
	ThumbLX      int16
	ThumbLY      int16
	ThumbRX      int16
	ThumbRY      int16
}

type xinputState struct {
	PacketNumber uint32
	Gamepad      xinputGamepad
}

type xinputVibration struct {
	LeftMotorSpeed  uint16
	RightMotorSpeed uint16
}

var (
	xinputOnce         sync.Once
	xinputGetStateAddr uintptr
	xinputSetState     *syscall.LazyProc
	xinputReady        bool
)

func initXInput() bool {
	xinputOnce.Do(func() {
		kernel32 := syscall.NewLazyDLL("kernel32.dll")
		getProcAddress := kernel32.NewProc("GetProcAddress")
		hasGetProcAddr := getProcAddress.Find() == nil

		for _, name := range []string{"xinput1_4.dll", "xinput1_3.dll", "xinput9_1_0.dll"} {
			dll := syscall.NewLazyDLL(name)
			if dll.Load() != nil {
				continue
			}
			// Prefer undocumented Ordinal 100 (XInputGetStateEx) so the Guide button (0x0400) is preserved.
			if hasGetProcAddr && name != "xinput9_1_0.dll" {
				addr, _, _ := getProcAddress.Call(dll.Handle(), uintptr(100))
				if addr != 0 {
					xinputGetStateAddr = addr
				}
			}
			if xinputGetStateAddr == 0 {
				getP := dll.NewProc("XInputGetState")
				if getP.Find() != nil {
					continue
				}
				xinputGetStateAddr = getP.Addr()
			}
			setP := dll.NewProc("XInputSetState")
			if setP.Find() == nil {
				xinputSetState = setP
			}
			xinputReady = true
			return
		}
	})
	return xinputReady
}

func (s *Session) gamepadLoop() {
	if !initXInput() {
		return
	}
	s.pollGamepads(func(i int) (stream.GamepadState, bool) {
		var st xinputState
		ret, _, _ := syscall.SyscallN(xinputGetStateAddr, uintptr(i), uintptr(unsafe.Pointer(&st)))
		gp := st.Gamepad
		return stream.GamepadState{
			Index: i, Buttons: gp.Buttons, LT: gp.LeftTrigger, RT: gp.RightTrigger,
			LX: gp.ThumbLX, LY: gp.ThumbLY, RX: gp.ThumbRX, RY: gp.ThumbRY,
		}, ret == 0
	})
}

func SetNativeGamepadRumble(index int, large, small uint8) {
	if index < 0 || index > 3 || !initXInput() || xinputSetState == nil {
		return
	}
	vib := xinputVibration{
		LeftMotorSpeed:  uint16(large) * 257,
		RightMotorSpeed: uint16(small) * 257,
	}
	_, _, _ = xinputSetState.Call(uintptr(index), uintptr(unsafe.Pointer(&vib)))
}
