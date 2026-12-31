package hostagent

import (
	"context"
	"sync"
)

// Only the Windows host installs this hook. Preview, tool and standalone
// diagnostic captures never enter the desktop peer lifecycle.
var platformDisplayRequest func() func()

type physicalCapture struct {
	ctx  context.Context
	peer *peerSession
}

type displayPower struct {
	mu       sync.Mutex
	captures map[*physicalCapture]struct{}
	request  func() func()
	release  func()
}

func (a *Agent) trackDisplayPower(ctx context.Context, ps *peerSession, physical bool) func() {
	p := &a.displayPower
	if p.request == nil || !physical || ps.headless || ps.assistance() || ctx.Err() != nil {
		return func() {}
	}
	// A new capture can start before the previous encoder has finished
	// draining. Key by generation so late cleanup cannot remove its successor.
	c := &physicalCapture{ctx, ps}
	p.mu.Lock()
	if p.captures == nil {
		p.captures = make(map[*physicalCapture]struct{})
	}
	p.captures[c] = struct{}{}
	p.updateLocked(a.privacyActive.Load())
	p.mu.Unlock()

	remove := func() {
		p.mu.Lock()
		delete(p.captures, c)
		p.updateLocked(a.privacyActive.Load())
		p.mu.Unlock()
	}
	stop := context.AfterFunc(ctx, remove)
	return func() {
		if stop() {
			remove()
		}
	}
}

func (a *Agent) refreshDisplayPower() {
	p := &a.displayPower
	if p.request != nil {
		p.mu.Lock()
		p.updateLocked(a.privacyActive.Load())
		p.mu.Unlock()
	}
}

func (p *displayPower) updateLocked(private bool) {
	if !private {
		for c := range p.captures {
			if c.ctx.Err() == nil && !c.peer.probing.Load() && !c.peer.standby.Load() {
				if p.release == nil {
					p.release = p.request()
				}
				return
			}
		}
	}
	if p.release != nil {
		p.release()
		p.release = nil
	}
}
