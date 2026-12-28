package hostagent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"sync/atomic"
	"time"
)

// Desktop microphone frames share the ordered control channel. Only a
// confirmed virtual input may receive them. Never fall back to speakers.
const (
	micRate      = 16000
	micPCMBytes  = micRate * 2 / 50 // 20 ms of mono PCM16LE
	micTag       = 0x05
	micIdle      = 5 * time.Second
	micHeartbeat = 2 * time.Second
)

type micDevice interface {
	write([]byte) bool
	close()
}

type micSession struct {
	peer   *peerSession
	id     uint32
	frames chan [micPCMBytes]byte
	ready  atomic.Bool
	cancel context.CancelFunc
}

type micRouter struct {
	active atomic.Pointer[micSession]
	open   func(context.Context) micDevice
}

var hostMic = micRouter{open: openVirtualMic}

func (m *micRouter) start(ps *peerSession, id uint32, ack func(bool, string) bool) {
	if id == 0 || ps.rootCtx == nil || ps.rootCtx.Err() != nil || ps.headless || ps.probing.Load() || ps.standby.Load() {
		return
	}
	ctx, cancel := context.WithCancel(ps.rootCtx)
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
				if ctx.Err() != nil || ps.standby.Load() {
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

func (m *micRouter) stop(ps *peerSession, id uint32) {
	if s := m.active.Load(); s != nil && s.peer == ps && (id == 0 || s.id == id) {
		s.ready.Store(false)
		s.cancel()
	}
}

func (m *micRouter) push(ps *peerSession, raw []byte) {
	if len(raw) != 5+micPCMBytes || raw[0] != micTag {
		return
	}
	s := m.active.Load()
	if s == nil || s.peer != ps || !s.ready.Load() || s.id != binary.BigEndian.Uint32(raw[1:5]) || ps.standby.Load() || ps.probing.Load() {
		return
	}
	// Own the bytes before the network reader reuses its buffer.
	select {
	case s.frames <- [micPCMBytes]byte(raw[5:]):
	default: // Keep the queue bounded even if an audio driver stops draining.
	}
}

func (ps *peerSession) startMic(id uint32) {
	hostMic.start(ps, id, func(ok bool, reason string) bool {
		packet, _ := json.Marshal(struct {
			Type  string `json:"type"`
			Mic   uint32 `json:"mic"`
			OK    bool   `json:"ok"`
			Error string `json:"error,omitempty"`
		}{"mic.ack", id, ok, reason})
		// Busy is synchronous on the control reader. All other replies
		// originate on the audio worker and may wait briefly for delivery.
		if reason == "busy" {
			return ps.sendControl(ps.rootCtx, packet, false, false)
		}
		ctx, cancel := context.WithTimeout(ps.rootCtx, 500*time.Millisecond)
		defer cancel()
		return ps.sendControl(ctx, packet, false, true)
	})
}
