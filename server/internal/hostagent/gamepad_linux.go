//go:build linux

package hostagent

import (
	"log"
	"os"
	"sync"
	"syscall"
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

var (
	uinputMu       sync.Mutex
	uinputDevs     [4]*os.File
	uinputWarnOnce sync.Once
	noticeMu       sync.RWMutex
	noticeHandler  func(msg string)
)

func SetGamepadRumbleHandler(_ func(index int, large, small uint8)) {}

func SetGamepadNoticeHandler(fn func(msg string)) {
	noticeMu.Lock()
	noticeHandler = fn
	noticeMu.Unlock()
}

func ioctlInt(fd uintptr, req uintptr, val uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, val)
	if errno != 0 {
		return errno
	}
	return nil
}

func openUInputGamepad(index int) *os.File {
	f, err := os.OpenFile("/dev/uinput", os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		uinputWarnOnce.Do(func() {
			log.Printf("[gamepad] cannot open /dev/uinput (%v); add user to input group or grant uinput permission for Linux virtual gamepad", err)
			noticeMu.RLock()
			fn := noticeHandler
			noticeMu.RUnlock()
			if fn != nil {
				go fn("Linux 被控端缺少 /dev/uinput 权限，远程手柄暂不可用")
			}
		})
		return nil
	}
	fd := f.Fd()
	fail := func() *os.File {
		_ = f.Close()
		return nil
	}
	if ioctlInt(fd, uiSetEvBit, evKey) != nil || ioctlInt(fd, uiSetEvBit, evAbs) != nil {
		return fail()
	}
	for _, btn := range []uintptr{btnSouth, btnEast, btnNorth, btnWest, btnTL, btnTR, btnSelect, btnStart, btnMode, btnThumbL, btnThumbR} {
		if ioctlInt(fd, uiSetKeyBit, btn) != nil {
			return fail()
		}
	}
	for _, ax := range []uintptr{absX, absY, absZ, absRX, absRY, absRZ, absHat0X, absHat0Y} {
		if ioctlInt(fd, uiSetAbsBit, ax) != nil {
			return fail()
		}
	}

	var udev uinputUserDev
	copy(udev.Name[:], "XDesk Virtual Xbox 360 Controller")
	udev.Bustype = busUSB
	udev.Vendor = 0x045e
	udev.Product = 0x028e
	udev.Version = 0x0110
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
		return fail()
	}
	if ioctlInt(fd, uiDevCreate, 0) != nil {
		return fail()
	}
	log.Printf("[gamepad] virtual Xbox 360 controller #%d created via /dev/uinput", index)
	return f
}

func emitUInputBatch(f *os.File, events []linuxInputEvent) {
	if len(events) == 0 {
		return
	}
	size := uintptr(len(events)) * unsafe.Sizeof(events[0])
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&events[0])), size)
	_, _ = f.Write(raw)
}

func invertLinuxAxis(v int16) int32 {
	if v == -32768 {
		return 32767
	}
	return int32(-v)
}

func InjectGamepadState(index int, buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) {
	if index < 0 || index > 3 {
		return
	}
	uinputMu.Lock()
	defer uinputMu.Unlock()
	f := uinputDevs[index]
	if f == nil {
		f = openUInputGamepad(index)
		if f == nil {
			return
		}
		uinputDevs[index] = f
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
	emitUInputBatch(f, events)
}

func ReleaseGamepads() {
	uinputMu.Lock()
	defer uinputMu.Unlock()
	for i, f := range uinputDevs {
		if f != nil {
			_ = ioctlInt(f.Fd(), uiDevDestr, 0)
			_ = f.Close()
			uinputDevs[i] = nil
		}
	}
}
