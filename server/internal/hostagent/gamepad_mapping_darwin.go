//go:build darwin && cgo

package hostagent

import (
	"context"
	"encoding/json"
	"math"
	"math/bits"
	"os"
	"sync/atomic"
	"time"

	"xdesk/server/internal/hostagent/gamepad"
	"xdesk/server/internal/stream"
)

// Distinct ownership means releasing a mapped key cannot release a real
// remote keyboard key, or another player's mapped key, held at the same time.
type mappedPad struct {
	owner      *peerSession
	inputs     *heldInputs
	move       func(int, int)
	down       uint32
	right      atomic.Uint32
	stop, done chan struct{}
}

func newMappedPad(ctx context.Context, inputs *heldInputs, move func(int, int)) *mappedPad {
	return &mappedPad{owner: &peerSession{rootCtx: ctx}, inputs: inputs, move: move}
}

// Bits 0..15 correspond to XUSB, 16..19 to WASD and 20..21 to triggers.
var padControls = [...]heldControl{
	0: {vk: 0x26}, 1: {vk: 0x28}, 2: {vk: 0x25}, 3: {vk: 0x27},
	4: {vk: 0x1b}, 5: {vk: 0x09}, 6: {vk: 0x10}, 7: {vk: 'C'},
	8: {vk: 'Q'}, 9: {vk: 'F'},
	12: {vk: 0x20}, 13: {vk: 0x11}, 14: {vk: 'R'}, 15: {vk: 'E'},
	16: {vk: 'W'}, 17: {vk: 'A'}, 18: {vk: 'S'}, 19: {vk: 'D'}, 20: {button: 2}, 21: {button: 0},
}

func padPressed(s stream.GamepadState, prev uint32) uint32 {
	keys := uint32(s.Buttons & 0xf3ff)
	for i, v := range [...]int{int(s.LY), -int(s.LX), -int(s.LY), int(s.LX), int(s.LT) * 128, int(s.RT) * 128} {
		bit := uint32(1) << (16 + i)
		if v >= 12500 || (v >= 8500 && prev&bit != 0) {
			keys |= bit
		}
	}
	return keys
}

func (p *mappedPad) Write(s stream.GamepadState) string {
	next := padPressed(s, p.down)
	for changed := p.down ^ next; changed != 0; changed &= changed - 1 {
		bit := bits.TrailingZeros32(changed)
		p.inputs.set(p.owner, padControls[bit], next&(1<<bit) != 0)
	}
	p.down = next
	if int64(s.RX)*int64(s.RX)+int64(s.RY)*int64(s.RY) <= 6500*6500 {
		p.stopAim()
		return ""
	}
	p.right.Store(uint32(uint16(s.RX))<<16 | uint32(uint16(s.RY)))
	if p.stop == nil {
		p.stop, p.done = make(chan struct{}), make(chan struct{})
		go p.aim(p.stop, p.done)
	}
	return ""
}

// Keep aiming while an unchanged stick is held. No polling at rest.
func (p *mappedPad) aim(stop, done chan struct{}) {
	defer close(done)
	tick := time.NewTicker(8 * time.Millisecond)
	defer tick.Stop()
	var fx, fy float64
	for {
		select {
		case <-p.owner.rootCtx.Done():
			return
		case <-stop:
			return
		case <-tick.C:
			raw := p.right.Load()
			x, y := float64(int16(raw>>16)), -float64(int16(raw))
			mag := math.Hypot(x, y)
			if mag <= 6500 {
				continue
			}
			speed := min(1.0, (mag-6500)/(32767-6500))
			scale := (4 + 16*speed) * speed / mag
			fx += x * scale
			fy += y * scale
			dx, dy := int(fx), int(fy)
			if dx != 0 || dy != 0 {
				fx -= float64(dx)
				fy -= float64(dy)
				p.move(dx, dy)
			}
		}
	}
}

func (p *mappedPad) stopAim() {
	if p.stop != nil {
		close(p.stop)
		<-p.done
		p.stop, p.done = nil, nil
	}
}
func (p *mappedPad) Close() {
	p.stopAim()
	p.inputs.release(p.owner)
	p.down = 0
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

func (a *Agent) openGamepad(client *gamepad.Client, index int) (gamepad.Device, string) {
	if macGamepadMapping(a.cfg.SessionSettings) {
		if !macPadMappingTrusted() {
			return nil, "gamepad_mac_access"
		}
		return newMappedPad(client.Context(), &a.inputs, InjectMouseRelative), "gamepad_mac_mapped"
	}
	return a.gamepads.OpenDevice(index)
}

// VirtualGamepadEntitled is the capability reported by the host CLI.
func VirtualGamepadEntitled() bool { return gamepad.VirtualGamepadEntitled() }
