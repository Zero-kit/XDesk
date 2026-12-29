//go:build darwin && cgo

package hostagent

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation -framework Foundation -framework Security
#include "gamepad_darwin.h"
*/
import "C"

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"runtime/cgo"
	"sync"
	"time"
	"unsafe"

	"xdesk/server/internal/stream"
)

// Generic desktop game pad. Do not spoof any physical controller's identity.
// Two bytes of buttons, a nullable 8-way hat, four signed axes and two triggers.
var padHIDDescriptor = func() []byte {
	input := []byte{
		0x05, 0x01, 0x09, 0x05, 0xa1, 0x01,
		0x05, 0x09, 0x19, 0x01, 0x29, 0x0b, 0x15, 0x00, 0x25, 0x01, 0x75, 0x01, 0x95, 0x0b, 0x81, 0x02,
		0x75, 0x05, 0x95, 0x01, 0x81, 0x03,
		0x05, 0x01, 0x09, 0x39, 0x15, 0x00, 0x25, 0x07, 0x35, 0x00, 0x46, 0x3b, 0x01, 0x65, 0x14,
		0x75, 0x04, 0x95, 0x01, 0x81, 0x42, 0x81, 0x03, 0x65, 0x00, 0x45, 0x00,
		0x09, 0x30, 0x09, 0x31, 0x09, 0x33, 0x09, 0x34,
		0x16, 0x00, 0x80, 0x26, 0xff, 0x7f, 0x75, 0x10, 0x95, 0x04, 0x81, 0x02,
		0x09, 0x32, 0x09, 0x35, 0x15, 0x00, 0x26, 0xff, 0x00, 0x75, 0x08, 0x95, 0x02, 0x81, 0x02,
	}
	for range 2 {
		input = append(input, macHapticCollection[:]...)
	}
	return append(input, 0xc0)
}()

func macHIDReport(s stream.GamepadState) [13]byte {
	var b [13]byte
	// XUSB A B X Y LB RB Back Start L3 R3 Guide.
	for i, mask := range [...]uint16{0x1000, 0x2000, 0x4000, 0x8000, 0x0100, 0x0200, 0x0020, 0x0010, 0x0040, 0x0080, 0x0400} {
		if s.Buttons&mask != 0 {
			b[i/8] |= 1 << (i % 8)
		}
	}
	b[2] = [...]byte{8, 0, 4, 8, 6, 7, 5, 8, 2, 1, 3, 8, 8, 8, 8, 8}[s.Buttons&15]
	for i, x := range [...]int16{s.LX, s.LY, s.RX, s.RY} {
		if i%2 != 0 {
			x = int16(min(32767, -int(x)))
		}
		binary.LittleEndian.PutUint16(b[3+2*i:], uint16(x))
	}
	b[11], b[12] = s.LT, s.RT
	return b
}

type macHIDPad struct {
	// Device writes and close are serialized by padRouter.mu. Keep the
	// feedback lock out of IOKit calls, which can invoke our report blocks.
	device unsafe.Pointer
	token  cgo.Handle
	active bool
	router *padRouter
	index  int

	mu     sync.Mutex
	closed bool
	motors [2]macMotor
	last   [2]byte
	timer  *time.Timer
}

func (p *macHIDPad) write(s stream.GamepadState) string {
	if p.device == nil {
		return "gamepad_mac_hid"
	}
	if !p.active {
		// The router binds the device before the first write. Delay exposure
		// until now so an application's first output has the right owner.
		C.xdesk_pad_activate(p.device, C.uintptr_t(p.token))
		p.active = true
	}
	report := macHIDReport(s)
	if C.xdesk_pad_input(p.device, (*C.uint8_t)(unsafe.Pointer(&report[0])), C.int(len(report))) != 0 {
		p.shutdown()
		return "gamepad_mac_hid"
	}
	return ""
}

func (p *macHIDPad) close() {
	if p.device != nil && p.active {
		p.write(stream.GamepadState{})
	}
	p.shutdown()
}

func (p *macHIDPad) shutdown() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		p.motors = [2]macMotor{}
		p.updateLocked(time.Now())
	}
	p.mu.Unlock()
	if p.device != nil {
		active := C.int(0)
		if p.active {
			active = 1
		}
		C.xdesk_pad_close(p.device, C.uintptr_t(p.token), active)
		p.device = nil
	}
}

// Only the host can opt into keyboard emulation. Never derive this choice
// from a remote preference or automatically map on virtual-device failure.
func macGamepadMapping(path string) bool {
	if path == "" {
		return false
	}
	data, err := os.ReadFile(path)
	var cfg struct {
		Enabled bool `json:"mac_gamepad_mapping"`
	}
	return err == nil && json.Unmarshal(data, &cfg) == nil && cfg.Enabled
}

// VirtualGamepadEntitled checks only this process's entitlement. It never
// creates a virtual device, prompts for permission or loads a user setting.
func VirtualGamepadEntitled() bool { return C.xdesk_pad_entitled() != 0 }

func (a *Agent) openGamepad(ps *peerSession, index int) (hostPad, string) {
	if macGamepadMapping(a.cfg.SessionSettings) {
		if !macPadMappingTrusted() {
			return nil, "gamepad_mac_access"
		}
		return newMappedPad(ps, &a.inputs, InjectMouseRelative), "gamepad_mac_mapped"
	}
	if !VirtualGamepadEntitled() {
		return nil, "gamepad_mac_permission"
	}
	p := newMacHIDPad(&a.gamepads, index)
	h := cgo.NewHandle(p)
	p.token = h
	p.device = C.xdesk_pad_open(C.int(index), (*C.uint8_t)(unsafe.Pointer(&padHIDDescriptor[0])), C.int(len(padHIDDescriptor)), C.uintptr_t(h))
	if p.device == nil {
		h.Delete()
		return nil, "gamepad_mac_hid"
	}
	return p, ""
}

// IOKit owns a callback per virtual device, bound directly to the router.
func SetGamepadRumbleHandler(func(int, uint8, uint8)) {}
func ReleaseGamepads()                                {} // Each padBinding owns and cancels its device.
