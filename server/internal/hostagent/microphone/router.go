package microphone

import (
	"context"
	"encoding/binary"

	"sync/atomic"
	"time"
)

// Desktop microphone frames share the ordered control channel. Only a
// confirmed virtual input may receive them. Never fall back to speakers.
const (
	micRate      = 16000
	micPCMBytes  = micRate * 2 / 50 // 20 ms of mono PCM16LE
	Tag          = 0x05
	micIdle      = 5 * time.Second
	micHeartbeat = 2 * time.Second
)

type micDevice interface {
	write([]byte) bool
	close()
}

type micSession struct {
	peer   Source
	id     uint32
	frames chan [micPCMBytes]byte
	ready  atomic.Bool
	cancel context.CancelFunc
}

type Router struct {
	active atomic.Pointer[micSession]
	open   func(context.Context) micDevice
}

// Source is a stable, comparable session identity. An inactive route
// returns nil so a warm-up or standby session cannot feed the device.
type Source interface{ ActiveMicContext() context.Context }

func New() *Router { return &Router{open: openVirtualMic} }

func (m *Router) Start(ps Source, id uint32, ack func(bool, string) bool) {
	root := ps.ActiveMicContext()
	if id == 0 || root == nil || root.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(root)
	s := &micSession{peer: ps, id: id, frames: make(chan [micPCMBytes]byte, 3), cancel: cancel}
	if !m.active.CompareAndSwap(nil, s) {
		cancel()
		ack(false, "busy")
		return
	}
	// Device setup, play and teardown must not stall key and pointer events.
	go func() {
		defer m.active.CompareAndSwap(s, nil)
		defer cancel()
		dev := m.open(ctx)
		if dev == nil {
			if ctx.Err() == nil {
				ack(false, "unavailable")
			}
			return
		}
		defer dev.close()
		if ctx.Err() != nil {
			return
		}
		s.ready.Store(true)
		if !ack(true, "") {
			return
		}
		nextAck := time.Now().Add(micHeartbeat)
		idle := time.NewTimer(micIdle)
		defer idle.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-idle.C:
				ack(false, "idle")
				return
			case frame := <-s.frames:
				if ctx.Err() != nil || ps.ActiveMicContext() == nil {
					return
				}
				if !dev.write(frame[:]) {
					ack(false, "write")
					return
				}
				idle.Reset(micIdle)
				// Only a successful device write renews the client capture lease.
				if now := time.Now(); !now.Before(nextAck) {
					if !ack(true, "") {
						return
					}
					nextAck = now.Add(micHeartbeat)
				}
			}
		}
	}()
}

func (m *Router) Stop(ps Source, id uint32) {
	if s := m.active.Load(); s != nil && s.peer == ps && (id == 0 || s.id == id) {
		s.ready.Store(false)
		s.cancel()
	}
}

func (m *Router) Push(ps Source, raw []byte) {
	if len(raw) != 5+micPCMBytes || raw[0] != Tag {
		return
	}
	s := m.active.Load()
	if s == nil || s.peer != ps || !s.ready.Load() || s.id != binary.BigEndian.Uint32(raw[1:5]) || ps.ActiveMicContext() == nil {
		return
	}
	// Own the bytes before the network reader reuses its buffer.
	select {
	case s.frames <- [micPCMBytes]byte(raw[5:]):
	default: // Keep the queue bounded even if an audio driver stops draining.
	}
}
