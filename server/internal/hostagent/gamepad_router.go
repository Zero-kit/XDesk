package hostagent

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/messages"
	"xdesk/server/internal/stream"
)

// A controller index is local to its connection. The OS has a shared pool
// of virtual controllers. Keep ownership until reset, including while idle,
// so a game's delayed force-feedback replies reach the correct player.
type hostPad interface {
	write(stream.GamepadState) string
	close()
}
type padBinding struct {
	peer   *peerSession
	local  int
	device hostPad

	// Motor updates must never wait for the network on a driver thread.
	feedback sync.Mutex
	motors   [2]uint8
	wake     chan struct{}
}
type padRouter struct {
	mu      sync.Mutex
	slots   [4]atomic.Pointer[padBinding]
	open    func(*peerSession, int) (hostPad, string)
	stopped bool
}

func (ps *peerSession) routeGamepad(pad stream.GamepadState) {
	var notice string
	if ps.pads == nil {
		if pad != (stream.GamepadState{Index: pad.Index}) {
			notice = "gamepad_unsupported"
		}
	} else {
		notice = ps.pads.write(ps, pad)
	}
	if notice != "" && notice != ps.gamepadNotice {
		payload, _ := messages.Marshal(map[string]any{"type": "gp.notice", "message": notice})
		if ps.sendControl(ps.rootCtx, payload, false, false) {
			ps.gamepadNotice = notice
		}
	}
}

func (r *padRouter) write(ps *peerSession, pad stream.GamepadState) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || ps.rootCtx.Err() != nil || ps.standby.Load() || ps.probing.Load() {
		return ""
	}
	if failed := ps.unavailablePads[pad.Index]; failed != "" {
		return failed
	}
	unused := -1
	for i := range r.slots {
		binding := r.slots[i].Load()
		if binding == nil {
			if unused < 0 || i == pad.Index {
				unused = i
			}
			continue
		}
		if binding.peer == ps && binding.local == pad.Index {
			return binding.device.write(pad)
		}
	}
	if pad == (stream.GamepadState{Index: pad.Index}) {
		return ""
	}
	if unused < 0 {
		return "gamepad_full"
	}
	if r.open == nil {
		return "gamepad_unsupported"
	}
	device, notice := r.open(ps, unused)
	// Failed opens are retried only after the next explicit reset. In
	// particular a missing HID entitlement must not trigger a probe per frame.
	if device == nil {
		ps.unavailablePads[pad.Index] = notice
		return notice
	}
	r.slots[unused].Store(&padBinding{peer: ps, local: pad.Index, device: device})
	if failure := device.write(pad); failure != "" {
		r.slots[unused].Store(nil)
		device.close()
		ps.unavailablePads[pad.Index] = failure
		return failure
	}
	return notice
}

func (r *padRouter) rumble(index int, large, small uint8) {
	if index < 0 || index >= len(r.slots) {
		return
	}
	r.rumbleBound(index, r.slots[index].Load(), large, small)
}

func (r *padRouter) rumbleBound(index int, b *padBinding, large, small uint8) {
	if b == nil || index < 0 || index >= len(r.slots) || r.slots[index].Load() != b {
		return
	}
	b.feedback.Lock()
	defer b.feedback.Unlock()
	if r.slots[index].Load() != b {
		return
	}
	b.motors = [2]uint8{large, small}
	if b.wake == nil {
		if large == 0 && small == 0 {
			return
		}
		b.wake = make(chan struct{}, 1)
		go r.play(index, b)
		return
	}
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// The receiver cuts power after 800 ms without a refresh, even if a stop
// gets lost. Refresh only while a motor is actually running.
func (r *padRouter) play(index int, b *padBinding) {
	ps := b.peer
	var timer *time.Timer
	for {
		b.feedback.Lock()
		level := b.motors
		wake := b.wake
		stopping := level == [2]uint8{}
		portal := ps.portal.Load()
		if ps.rootCtx.Err() != nil || ps.standby.Load() || ps.probing.Load() || ps.headless || (portal != nil && !portal.desktopGranted) || r.slots[index].Load() != b {
			b.wake = nil
			b.feedback.Unlock()
			return
		}
		b.feedback.Unlock()
		payload, _ := json.Marshal(struct {
			Type  string `json:"type"`
			I     int    `json:"i"`
			Large uint8  `json:"large"`
			Small uint8  `json:"small"`
		}{"gp.rumble", b.local, level[0], level[1]})
		ps.sendControl(ps.rootCtx, payload, false, false)
		if stopping {
			b.feedback.Lock()
			if b.motors == level {
				b.wake = nil
				b.feedback.Unlock()
				return
			}
			b.feedback.Unlock()
			continue
		}
		if timer == nil {
			timer = time.NewTimer(250 * time.Millisecond)
			defer timer.Stop()
		} else {
			timer.Reset(250 * time.Millisecond)
		}
		select {
		case <-ps.rootCtx.Done():
			return
		case <-wake:
		case <-timer.C:
		}
	}
}

func (r *padRouter) release(ps *peerSession, local int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.slots {
		if b := r.slots[i].Load(); b != nil && b.peer == ps && b.local == local {
			r.slots[i].Store(nil)
			b.device.close()
			return
		}
	}
}

func (r *padRouter) closeAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	for i := range r.slots {
		if b := r.slots[i].Swap(nil); b != nil {
			b.device.close()
		}
	}
}
