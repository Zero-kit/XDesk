//go:build darwin && cgo

package hostagent

import "C"

import (
	"encoding/binary"
	"runtime/cgo"
	"time"
	"unsafe"
)

// USB-IF HID Usage Tables 1.5, §17. Two Simple Haptic Controllers inside
// the Game Pad collection, in strong/weak order. A client must actually
// support HID Haptics, not just recognize the gamepad's input report.
const (
	macWaveformRumble = 0x1005
	macCutoffMax      = 10
	macFeatureSize    = 10
	macOutputSize     = 4
)

var macHapticCollection = [...]byte{
	0x05, 0x0e, 0x09, 0x01, 0xa1, 0x02, // Haptics, Simple Haptic Controller (logical)
	// Read-only waveform and duration lists. Ordinals 1 (None) and 2
	// (Stop) are implicit. Only ordinal 3 (Rumble) is declared.
	0x09, 0x10, 0xa1, 0x02, 0x05, 0x0a, 0x09, 0x03,
	0x15, 0x00, 0x26, 0xff, 0xff, 0x75, 0x10, 0x95, 0x01, 0xb1, 0x02, 0xc0,
	0x05, 0x0e, 0x09, 0x11, 0xa1, 0x02, 0x05, 0x0a, 0x09, 0x03, 0xb1, 0x02, 0xc0,
	// Continuous rumble requires a Waveform Cutoff Time (seconds).
	0x05, 0x0e, 0x09, 0x28, 0x15, 0x01, 0x25, macCutoffMax, 0x75, 0x08, 0xb1, 0x02,
	// Manual Trigger (ordinal 1..3, null 0), Intensity (0..100%).
	0x09, 0x21, 0x25, 0x03, 0x91, 0x42,
	0x09, 0x23, 0x15, 0x00, 0x25, 0x64, 0x91, 0x02,
	0xc0,
}

type macMotor struct {
	start         time.Time
	level, cutoff byte
}

func newMacHIDPad(router *padRouter, index int) *macHIDPad {
	return &macHIDPad{router: router, index: index, motors: [2]macMotor{{cutoff: 2}, {cutoff: 2}}}
}

//export xdeskPadReleased
func xdeskPadReleased(token uintptr) {
	cgo.Handle(token).Delete()
}

//export xdeskPadFeature
func xdeskPadFeature(token uintptr, data *byte, capacity int64) int32 {
	if data == nil || capacity < macFeatureSize {
		return 0
	}
	p := cgo.Handle(token).Value().(*macHIDPad)
	b := (*[macFeatureSize]byte)(unsafe.Pointer(data))
	if !p.feature(b) {
		return 0
	}
	return macFeatureSize
}

//export xdeskPadSet
func xdeskPadSet(token uintptr, feature int32, data *byte, size int64) int32 {
	if data == nil || (feature != 0 && size != macFeatureSize) || (feature == 0 && size != macOutputSize) {
		return 0
	}
	p := cgo.Handle(token).Value().(*macHIDPad)
	if p.setReport(feature != 0, unsafe.Slice(data, int(size))) {
		return 1
	}
	return 0
}

func (p *macHIDPad) feature(b *[macFeatureSize]byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	for i, m := range p.motors {
		record := b[5*i:]
		binary.LittleEndian.PutUint16(record, macWaveformRumble)
		binary.LittleEndian.PutUint16(record[2:], 0) // continuous
		record[4] = m.cutoff
	}
	return true
}

func (p *macHIDPad) setReport(feature bool, data []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	// Validate both controllers before applying either change.
	motors := p.motors
	now := time.Now()
	if feature {
		if len(data) != macFeatureSize {
			return false
		}
		for i := range motors {
			cutoff := data[5*i+4]
			if cutoff < 1 || cutoff > macCutoffMax {
				return false
			}
			// Writes to the two read-only lists are ignored.
			motors[i].cutoff = cutoff
		}
	} else {
		if len(data) != macOutputSize {
			return false
		}
		for i := range motors {
			trigger, percent := data[2*i], data[2*i+1]
			switch trigger {
			case 0, 1: // Null or Waveform None
			case 2: // Waveform Stop
				motors[i].level = 0
			case 3:
				if percent > 100 {
					return false
				}
				motors[i].start = now
				motors[i].level = byte((int(percent)*255 + 50) / 100)
			default:
				return false
			}
		}
	}
	p.motors = motors
	p.updateLocked(now)
	return true
}

// One deadline covers both motors. Recheck start times under the lock so
// an in-flight timer can never stop a retriggered motor or affect a new pad.
func (p *macHIDPad) updateLocked(now time.Time) {
	var next time.Time
	var levels [2]byte
	for i := range p.motors {
		m := &p.motors[i]
		if m.level == 0 {
			continue
		}
		until := m.start.Add(time.Duration(m.cutoff) * time.Second)
		if !until.After(now) {
			m.level = 0
			continue
		}
		if next.IsZero() || until.Before(next) {
			next = until
		}
		levels[i] = m.level
	}
	if next.IsZero() {
		if p.timer != nil {
			p.timer.Stop()
			p.timer = nil
		}
	} else if p.timer == nil {
		p.timer = time.AfterFunc(next.Sub(now), p.expire)
	} else {
		p.timer.Reset(next.Sub(now))
	}
	if levels == p.last {
		return
	}
	p.last = levels
	b := p.router.slots[p.index].Load()
	if b != nil && b.device == p {
		p.router.rumbleBound(p.index, b, levels[0], levels[1])
	}
}

func (p *macHIDPad) expire() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.updateLocked(time.Now())
	}
}
