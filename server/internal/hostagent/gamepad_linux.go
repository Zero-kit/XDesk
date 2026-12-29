//go:build linux

package hostagent

import (
	"log"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	uiSetEvBit  = 0x40045564
	uiSetKeyBit = 0x40045565
	uiSetAbsBit = 0x40045567
	uiDevCreate = 0x5501
	uiDevDestr  = 0x5502

	evSyn = 0x00
	evKey = 0x01
	evAbs = 0x03

	synReport = 0

	busUSB = 0x03

	btnSouth  = 0x130
	btnEast   = 0x131
	btnNorth  = 0x133
	btnWest   = 0x134
	btnTL     = 0x136
	btnTR     = 0x137
	btnSelect = 0x13a
	btnStart  = 0x13b
	btnMode   = 0x13c
	btnThumbL = 0x13d
	btnThumbR = 0x13e

	absX     = 0x00
	absY     = 0x01
	absZ     = 0x02
	absRX    = 0x03
	absRY    = 0x04
	absRZ    = 0x05
	absHat0X = 0x10
	absHat0Y = 0x11
)

type uinputUserDev struct {
	Name         [80]byte
	Bustype      uint16
	Vendor       uint16
	Product      uint16
	Version      uint16
	FFEffectsMax uint32
	Absmax       [64]int32
	Absmin       [64]int32
	Absfuzz      [64]int32
	Absflat      [64]int32
}

type linuxInputEvent struct {
	Time  syscall.Timeval
	Type  uint16
	Code  uint16
	Value int32
}

type uinputSlot struct {
	file       *os.File
	inputOnly  bool
	retryAfter time.Time
	motors     rumbleLevel
}

type linuxGamepads struct {
	sync.Mutex
	slots  [4]uinputSlot
	rumble func(index int, large, small uint8)
}

var (
	uinputPads     linuxGamepads
	uinputWarnOnce sync.Once
)

// The handler enqueues feedback on the pad router. It must not block or reenter.
func SetGamepadRumbleHandler(fn func(index int, large, small uint8)) {
	uinputPads.Lock()
	uinputPads.rumble = fn
	uinputPads.Unlock()
}

func ioctlInt(fd uintptr, req uintptr, val uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, val)
	if errno != 0 {
		return errno
	}
	return nil
}

func openUInputGamepad(rumble bool) (*os.File, error) {
	mode := os.O_WRONLY
	if rumble {
		mode = os.O_RDWR
	}
	f, err := os.OpenFile("/dev/uinput", mode|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if err := configureUInput(f, rumble); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func configureUInput(f *os.File, rumble bool) error {
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	ioctl := func(req, val uintptr) error {
		var ioctlErr error
		if err := conn.Control(func(fd uintptr) {
			ioctlErr = ioctlInt(fd, req, val)
		}); err != nil {
			return err
		}
		return ioctlErr
	}
	for _, ev := range []uintptr{evKey, evAbs} {
		if err := ioctl(uiSetEvBit, ev); err != nil {
			return err
		}
	}
	for _, btn := range []uintptr{btnSouth, btnEast, btnNorth, btnWest, btnTL, btnTR, btnSelect, btnStart, btnMode, btnThumbL, btnThumbR} {
		if err := ioctl(uiSetKeyBit, btn); err != nil {
			return err
		}
	}
	for _, ax := range []uintptr{absX, absY, absZ, absRX, absRY, absRZ, absHat0X, absHat0Y} {
		if err := ioctl(uiSetAbsBit, ax); err != nil {
			return err
		}
	}

	var udev uinputUserDev
	copy(udev.Name[:], "XDesk Virtual Xbox 360 Controller")
	udev.Bustype = busUSB
	udev.Vendor = 0x045e
	udev.Product = 0x028e
	udev.Version = 0x0110
	if rumble {
		// Only advertise feedback when netpoll can wake the reader for a stop
		// deadline and when the kernel accepts both force feedback capabilities.
		if err := f.SetReadDeadline(time.Time{}); err != nil {
			return err
		}
		if err := ioctl(uiSetEvBit, evFF); err != nil {
			return err
		}
		if err := ioctl(uiSetFFBit, ffRumble); err != nil {
			return err
		}
		udev.FFEffectsMax = ffEffectCount
	}
	for _, ax := range []int{absX, absY, absRX, absRY} {
		udev.Absmin[ax] = -32768
		udev.Absmax[ax] = 32767
		udev.Absfuzz[ax] = 16
		udev.Absflat[ax] = 128
	}
	for _, ax := range []int{absZ, absRZ} {
		udev.Absmin[ax] = 0
		udev.Absmax[ax] = 255
	}
	for _, ax := range []int{absHat0X, absHat0Y} {
		udev.Absmin[ax] = -1
		udev.Absmax[ax] = 1
	}

	raw := unsafe.Slice((*byte)(unsafe.Pointer(&udev)), unsafe.Sizeof(udev))
	if _, err := f.Write(raw); err != nil {
		return err
	}
	return ioctl(uiDevCreate, 0)
}

func (pads *linuxGamepads) openLocked(index int, open func(bool) (*os.File, error)) *os.File {
	slot := &pads.slots[index]
	if time.Now().Before(slot.retryAfter) {
		return nil
	}
	f, err := open(!slot.inputOnly)
	if err != nil && !slot.inputOnly {
		// A failed FF setup may have already set EV_FF. Retry on a fresh fd.
		ffErr := err
		f, err = open(false)
		if err == nil {
			slot.inputOnly = true
			log.Printf("[gamepad] #%d using input only (rumble unavailable: %v)", index, ffErr)
		}
	}
	if err != nil {
		slot.retryAfter = time.Now().Add(2 * time.Second)
		uinputWarnOnce.Do(func() {
			log.Printf("[gamepad] cannot configure /dev/uinput (%v); check uinput permissions", err)
		})
		return nil
	}
	slot.file = f
	if !slot.inputOnly {
		go pads.readFeedback(index, f, feedbackIOCTL(f))
	}
	log.Printf("[gamepad] virtual Xbox 360 controller #%d created via /dev/uinput", index)
	return f
}

func emitUInputBatch(f *os.File, events []linuxInputEvent) error {
	if len(events) == 0 {
		return nil
	}
	size := uintptr(len(events)) * unsafe.Sizeof(events[0])
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&events[0])), size)
	_, err := f.Write(raw)
	return err
}

func invertLinuxAxis(v int16) int32 {
	if v == -32768 {
		return 32767
	}
	return int32(-v)
}

func injectGamepadState(index int, buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) string {
	if index < 0 || index > 3 {
		return ""
	}
	uinputPads.Lock()
	defer uinputPads.Unlock()
	slot := &uinputPads.slots[index]
	f := slot.file
	if f == nil {
		f = uinputPads.openLocked(index, openUInputGamepad)
		if f == nil {
			return "gamepad_linux"
		}
	}

	bit := func(mask uint16) int32 {
		if buttons&mask != 0 {
			return 1
		}
		return 0
	}
	hatX := int32(0)
	if buttons&0x0004 != 0 {
		hatX = -1
	} else if buttons&0x0008 != 0 {
		hatX = 1
	}
	hatY := int32(0)
	if buttons&0x0001 != 0 {
		hatY = -1
	} else if buttons&0x0002 != 0 {
		hatY = 1
	}

	events := []linuxInputEvent{
		{Type: evKey, Code: btnSouth, Value: bit(0x1000)},
		{Type: evKey, Code: btnEast, Value: bit(0x2000)},
		{Type: evKey, Code: btnWest, Value: bit(0x4000)},
		{Type: evKey, Code: btnNorth, Value: bit(0x8000)},
		{Type: evKey, Code: btnTL, Value: bit(0x0100)},
		{Type: evKey, Code: btnTR, Value: bit(0x0200)},
		{Type: evKey, Code: btnSelect, Value: bit(0x0020)},
		{Type: evKey, Code: btnStart, Value: bit(0x0010)},
		{Type: evKey, Code: btnMode, Value: bit(0x0400)},
		{Type: evKey, Code: btnThumbL, Value: bit(0x0040)},
		{Type: evKey, Code: btnThumbR, Value: bit(0x0080)},
		{Type: evAbs, Code: absX, Value: int32(lx)},
		{Type: evAbs, Code: absY, Value: invertLinuxAxis(ly)},
		{Type: evAbs, Code: absZ, Value: int32(lt)},
		{Type: evAbs, Code: absRX, Value: int32(rx)},
		{Type: evAbs, Code: absRY, Value: invertLinuxAxis(ry)},
		{Type: evAbs, Code: absRZ, Value: int32(rt)},
		{Type: evAbs, Code: absHat0X, Value: hatX},
		{Type: evAbs, Code: absHat0Y, Value: hatY},
		{Type: evSyn, Code: synReport, Value: 0},
	}
	if err := emitUInputBatch(f, events); err != nil {
		uinputPads.closeLocked(index)
		slot.retryAfter = time.Now().Add(time.Second)
		return "gamepad_linux"
	}
	return ""
}

func (pads *linuxGamepads) closeLocked(index int) {
	slot := &pads.slots[index]
	if f := slot.file; f != nil {
		slot.file = nil
		_ = feedbackIOCTL(f)(uiDevDestr, nil)
		_ = f.Close()
	}
	if slot.motors != (rumbleLevel{}) {
		pads.publishLocked(index, rumbleLevel{})
	}
}

func ReleaseGamepads() {
	uinputPads.Lock()
	defer uinputPads.Unlock()
	for i := range uinputPads.slots {
		uinputPads.releaseLocked(i)
	}
}

func (pads *linuxGamepads) releaseLocked(index int) {
	pads.closeLocked(index)
	pads.slots[index] = uinputSlot{}
}

func releaseLinuxGamepad(index int) {
	if index < 0 || index >= len(uinputPads.slots) {
		return
	}
	uinputPads.Lock()
	uinputPads.releaseLocked(index)
	uinputPads.Unlock()
}

func (*Agent) openGamepad(_ *peerSession, index int) (hostPad, string) {
	return platformPad{index: index, release: releaseLinuxGamepad}, ""
}
