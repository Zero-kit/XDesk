// Package gamepad polls native controllers and coalesces unchanged reports.
package gamepad

import (
	"time"

	"xdesk/server/internal/stream"
)

const (
	PollInterval = 8 * time.Millisecond
	ScanInterval = 200 * time.Millisecond
)

type Reader func(int) (stream.GamepadState, bool)

type Poller[Route comparable] struct {
	Read      Reader
	owner     Route
	nextScan  time.Time
	connected uint8
	last      [4]stream.GamepadState
}

// XInput and GameController have four slots. Poll connected controllers at
// 125 Hz, but only look for newly attached hardware five times a second.
// A zero route suspends delivery and forces a full report on focus regain.
func (p *Poller[Route]) Sample(route Route, now time.Time, emit func(stream.GamepadState, bool)) time.Duration {
	var idle Route
	if route == idle {
		p.owner = idle
	} else {
		resync := p.owner != route
		p.owner = route
		scan := p.connected == 0 || resync || !now.Before(p.nextScan)
		if scan {
			p.nextScan = now.Add(ScanInterval)
		}
		for i := range p.last {
			connected := p.connected&(1<<i) != 0
			if !connected && !scan {
				continue
			}
			state, ok := p.Read(i)
			if !ok {
				if connected {
					p.connected &^= 1 << i
					p.last[i] = stream.GamepadState{}
					emit(stream.GamepadState{Index: i}, false)
				}
				continue
			}
			if resync || !connected || state != p.last[i] {
				p.connected |= 1 << i
				p.last[i] = state
				state.Index = i
				emit(state, true)
			}
		}
	}
	if p.connected == 0 {
		return ScanInterval
	}
	return PollInterval
}
