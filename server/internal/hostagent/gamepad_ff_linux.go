//go:build linux

package hostagent

import (
	"errors"
	"io"
	"log"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// Linux UAPI: linux/input.h and linux/uinput.h. The largest ff_effect
// union member (ff_periodic_effect) ends with a native pointer. Preserve
// its alignment and size on both 32 and 64 bit hosts, without a Go pointer.
type ffEffect struct {
	Type                                      uint16
	ID                                        int16
	Direction, TriggerButton, TriggerInterval uint16
	Length, Delay                             uint16 // milliseconds
	Rumble                                    struct {
		Strong, Weak uint16
		_            [20]byte
		_            uintptr
	}
}

type ffUpload struct {
	RequestID   uint32
	Retval      int32
	Effect, Old ffEffect
}

type ffErase struct {
	RequestID uint32
	Retval    int32
	EffectID  uint32
}

const (
	evFF            = 0x15
	evUInput        = 0x0101
	uiFFUpload      = 1
	uiFFErase       = 2
	ffRumble        = 0x50
	ffEffectCount   = 16
	uiSetFFBit      = 0x4004556b
	uiBeginFFUpload = 0xc00055c8 | unsafe.Sizeof(ffUpload{})<<16
	uiEndFFUpload   = 0x400055c9 | unsafe.Sizeof(ffUpload{})<<16
	uiBeginFFErase  = 0xc00055ca | unsafe.Sizeof(ffErase{})<<16
	uiEndFFErase    = 0x400055cb | unsafe.Sizeof(ffErase{})<<16
)

type ffIOCTL func(uintptr, unsafe.Pointer) error

func feedbackIOCTL(f *os.File) ffIOCTL {
	return func(cmd uintptr, data unsafe.Pointer) error {
		// Pin the open file description across the ioctl. Release may close
		// the reader and the OS may reuse its descriptor for a new slot.
		conn, err := f.SyscallConn()
		if err != nil {
			return err
		}
		var errno syscall.Errno
		err = conn.Control(func(fd uintptr) {
			_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, cmd, uintptr(data))
		})
		if err != nil {
			return err
		}
		if errno != 0 {
			return errno
		}
		return nil
	}
}

type rumbleLevel struct{ large, small uint8 }
type ffPlayback struct {
	effect  ffEffect
	start   time.Time
	repeats int32
}
type ffMixer [ffEffectCount]ffPlayback

// Each successful BEGIN needs a matching END, even for an invalid request.
// The application uploading/erasing an effect blocks until we acknowledge it.
func (m *ffMixer) handle(ev linuxInputEvent, now time.Time, call ffIOCTL) error {
	switch ev.Type {
	case evUInput:
		switch ev.Code {
		case uiFFUpload:
			req := ffUpload{RequestID: uint32(ev.Value)}
			if err := call(uiBeginFFUpload, unsafe.Pointer(&req)); err != nil {
				return err
			}
			id := req.Effect.ID
			if req.Effect.Type != ffRumble || id < 0 || id >= ffEffectCount {
				req.Retval = -int32(syscall.EINVAL)
			}
			if err := call(uiEndFFUpload, unsafe.Pointer(&req)); err != nil {
				return err
			}
			if req.Retval == 0 {
				// Updating a running effect changes its magnitudes without
				// requiring a second play command.
				m[id].effect = req.Effect
				m[id].start = now
			}
		case uiFFErase:
			req := ffErase{RequestID: uint32(ev.Value)}
			if err := call(uiBeginFFErase, unsafe.Pointer(&req)); err != nil {
				return err
			}
			if req.EffectID >= ffEffectCount {
				req.Retval = -int32(syscall.EINVAL)
			}
			if err := call(uiEndFFErase, unsafe.Pointer(&req)); err != nil {
				return err
			}
			if req.Retval == 0 {
				m[req.EffectID] = ffPlayback{}
			}
		}
	case evFF:
		if ev.Code < ffEffectCount && m[ev.Code].effect.Type == ffRumble {
			p := &m[ev.Code]
			p.start = now
			p.repeats = max(ev.Value, 0)
		}
	}
	return nil
}

func earlierFFDeadline(a, b time.Time) time.Time {
	if a.IsZero() || b.Before(a) {
		return b
	}
	return a
}

// Calculate only the next transition. No tickers or per-effect goroutines,
// even for long, repeated effects. A zero replay length plays until stopped.
func (m *ffMixer) mix(now time.Time) (rumbleLevel, time.Time) {
	var strong, weak uint32
	var next time.Time
	for i := range m {
		p := &m[i]
		if p.repeats == 0 {
			continue
		}
		e := &p.effect
		delay := time.Duration(e.Delay) * time.Millisecond
		period := delay + time.Duration(e.Length)*time.Millisecond
		elapsed := now.Sub(p.start)
		if e.Length > 0 {
			duration := period * time.Duration(p.repeats)
			if elapsed >= duration {
				p.repeats = 0
				continue
			}
			if delay == 0 {
				next = earlierFFDeadline(next, p.start.Add(duration))
			} else {
				elapsed %= period
				next = earlierFFDeadline(next, now.Add(period-elapsed))
			}
		}
		if elapsed < delay {
			next = earlierFFDeadline(next, now.Add(delay-elapsed))
			continue
		}
		strong += uint32(e.Rumble.Strong)
		weak += uint32(e.Rumble.Weak)
	}
	return rumbleLevel{uint8(min(strong, 0xffff) >> 8), uint8(min(weak, 0xffff) >> 8)}, next
}

func readFF(f *os.File, call ffIOCTL, publish func(rumbleLevel)) error {
	var m ffMixer
	var events [16]linuxInputEvent
	const size = int(unsafe.Sizeof(events[0]))
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&events[0])), size*len(events))
	var last rumbleLevel
	for {
		now := time.Now()
		level, next := m.mix(now)
		if level != last {
			publish(level)
			last = level
		}
		if err := f.SetReadDeadline(next); err != nil {
			return err
		}
		n, err := f.Read(raw)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		if err != nil {
			return err
		}
		if n%size != 0 {
			return io.ErrUnexpectedEOF
		}
		now = time.Now()
		for _, ev := range events[:n/size] {
			err := m.handle(ev, now, call)
			// An upload/erase may have already timed out in the kernel.
			if err != nil && err != syscall.EINVAL && err != syscall.ENOENT {
				return err
			}
		}
	}
}

func (pads *linuxGamepads) readFeedback(index int, f *os.File, call ffIOCTL) {
	err := readFF(f, call, func(level rumbleLevel) {
		pads.Lock()
		if pads.slots[index].file == f {
			pads.publishLocked(index, level)
		}
		pads.Unlock()
	})
	pads.Lock()
	defer pads.Unlock()
	if pads.slots[index].file == f {
		// Never leave a device advertising FF with no reader. The next
		// input report recreates it without FF until this session ends.
		pads.closeLocked(index)
		pads.slots[index].inputOnly = true
		log.Printf("[gamepad] #%d rumble reader failed, switching to input only: %v", index, err)
	}
}

// Enqueue while the slot still belongs to this file. The router coalesces
// updates and sends them outside the device lock, bound to this session.
func (pads *linuxGamepads) publishLocked(index int, level rumbleLevel) {
	pads.slots[index].motors = level
	if pads.rumble != nil {
		pads.rumble(index, level.large, level.small)
	}
}
