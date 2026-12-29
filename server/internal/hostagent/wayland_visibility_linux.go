package hostagent

import (
	"context"
	"sync"
	"sync/atomic"

	"xdesk/server/internal/hostagent/capture"
)

// Keep only the newest visibility change. Both the live graph and its CLI
// fallback consult this state, including after a failed control command.
type waylandVisibility struct {
	changed             chan struct{}
	target              atomic.Int32
	initial, foreground int
	refresh             func() int
}

// Called before publishing input, under ps.capLock. The callback owns no
// portal socket operations and can never affect a replacement generation.
func (p *waylandPortal) bindVisibility(ps *peerSession, input *portalInput, fps int) {
	v := &p.visibility
	v.changed = make(chan struct{}, 1)
	v.initial, v.foreground = ps.targetFPS, fps
	if v.initial <= 0 {
		v.initial = -1
	}
	v.refresh = sync.OnceValue(PrimaryRefreshRate)
	done := ps.capDone
	input.setFPS = func(target int) bool {
		if p.ctx.Err() != nil || ps.capDone != done || ps.portal.Load() != input {
			return false
		}
		if target <= 0 {
			target = -1 // automatic refresh, distinct from an unset request
		}
		v.target.Store(int32(target))
		select {
		case v.changed <- struct{}{}:
		default:
		}
		return true
	}
}

func (v *waylandVisibility) current(fallback int) int {
	n := int(v.target.Load())
	switch {
	case n == 0:
		return fallback
	case n == capture.BackgroundFPS:
		return n
	case v.foreground > capture.BackgroundFPS && n == v.initial:
		return v.foreground
	default:
		return capture.FPS(n, v.refresh())
	}
}

// Both gst-launch and the DMA-BUF encoder reopen at a different FPS.
// Keep the authorization and inputs alive, waiting for the old consumer
// to release its PipeWire remote before requesting a new one.
func (v *waylandVisibility) runAtVisibleFPS(ctx context.Context, initial int, run func(context.Context, int) error) error {
	for ctx.Err() == nil {
		fps := v.current(initial)
		child, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- run(child, fps) }()
		for ctx.Err() == nil && fps == v.current(initial) {
			select {
			case err := <-done:
				cancel()
				return err
			case <-ctx.Done():
			case <-v.changed:
			}
		}
		cancel()
		<-done
	}
	return ctx.Err()
}
