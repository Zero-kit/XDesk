// Package gamepad owns virtual controller slots, platform drivers and feedback.
// The agent retains peer lifetime, input authorization and sequence checks.
package gamepad

import (
	"context"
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
type Device interface {
	Write(stream.GamepadState) string
	Close()
}

// Client identifies one transport independently of its signaling ID.
// The caller serializes Route and Release with the session input lock.
type Client struct {
	ctx             context.Context
	active          func() bool
	send            func([]byte) bool
	router          *Router
	unavailablePads [4]string
	gamepadNotice   string
}

func (r *Router) Bind(ctx context.Context, active func() bool, send func([]byte) bool) *Client {
	return &Client{ctx: ctx, active: active, send: send, router: r}
}
func (c *Client) Context() context.Context { return c.ctx }
func (c *Client) Release(index int) {
	if index < 0 || index >= len(c.unavailablePads) {
		return
	}
	c.unavailablePads[index] = ""
	c.router.release(c, index)
}

type padBinding struct {
	peer   *Client
	local  int
	device Device

	// Motor updates must never wait for the network on a driver thread.
	feedback sync.Mutex
	motors   [2]uint8
	wake     chan struct{}
}
type Router struct {
	mu      sync.Mutex
	slots   [4]atomic.Pointer[padBinding]
	Open    func(*Client, int) (Device, string)
	stopped bool
}

func (ps *Client) Route(pad stream.GamepadState) {
	if pad.Index < 0 || pad.Index >= len(ps.unavailablePads) {
		return
	}
	notice := ps.router.write(ps, pad)
	if notice != "" && notice != ps.gamepadNotice {
		payload, _ := messages.Marshal(map[string]any{"type": "gp.notice", "message": notice})
		if ps.send(payload) {
			ps.gamepadNotice = notice
		}
	}
}

func (r *Router) write(ps *Client, pad stream.GamepadState) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || ps.ctx.Err() != nil || !ps.active() {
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
			return binding.device.Write(pad)
		}
	}
	if pad == (stream.GamepadState{Index: pad.Index}) {
		return ""
	}
	if unused < 0 {
		return "gamepad_full"
	}
	if r.Open == nil {
		return "gamepad_unsupported"
	}
	device, notice := r.Open(ps, unused)
	// Failed opens are retried only after the next explicit reset. In
	// particular a missing HID entitlement must not trigger a probe per frame.
	if device == nil {
		ps.unavailablePads[pad.Index] = notice
		return notice
	}
	r.slots[unused].Store(&padBinding{peer: ps, local: pad.Index, device: device})
	if failure := device.Write(pad); failure != "" {
		r.slots[unused].Store(nil)
		device.Close()
		ps.unavailablePads[pad.Index] = failure
		return failure
	}
	return notice
}

func (r *Router) Rumble(index int, large, small uint8) {
	if index < 0 || index >= len(r.slots) {
		return
	}
	r.rumbleBound(index, r.slots[index].Load(), large, small)
}

func (r *Router) rumbleBound(index int, b *padBinding, large, small uint8) {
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
func (r *Router) play(index int, b *padBinding) {
	ps := b.peer
	var timer *time.Timer
	for {
		b.feedback.Lock()
		level := b.motors
		wake := b.wake
		stopping := level == [2]uint8{}

		if ps.ctx.Err() != nil || !ps.active() || r.slots[index].Load() != b {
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
		ps.send(payload)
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
		case <-ps.ctx.Done():
			return
		case <-wake:
		case <-timer.C:
		}
	}
}

func (r *Router) release(ps *Client, local int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.slots {
		if b := r.slots[i].Load(); b != nil && b.peer == ps && b.local == local {
			r.slots[i].Store(nil)
			b.device.Close()
			return
		}
	}
}

func (r *Router) CloseAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	for i := range r.slots {
		if b := r.slots[i].Swap(nil); b != nil {
			b.device.Close()
		}
	}
}
