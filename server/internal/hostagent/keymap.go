package hostagent

import (
	"sync/atomic"

	hostinput "xdesk/server/internal/hostagent/input"
)

// On Wayland, block all input until this peer has an explicit grant. A
// pending, rejected or closed portal must never fall through to XTest.
var blockedPortalInput = &portalInput{send: func(byte, float64, float64) {}}

type portalInput struct {
	setFPS         func(int) bool // nonblocking, called with peer.capLock held
	cursor         func() hostinput.Observation
	cursorFailed   atomic.Bool
	send           func(kind byte, x, y float64)
	desktopGranted bool
}

func (p *portalInput) press(vk uint16, button int, down bool) {
	var state float64
	if down {
		state = 1
	}
	if vk != 0 {
		if sym := hostinput.LinuxKeysym(vk); sym != 0 {
			p.send('K', float64(sym), state)
		}
		return
	}
	buttons := [...]int{0x110, 0x112, 0x111, 0x113, 0x114}
	if button >= 0 && button < len(buttons) {
		p.send('B', float64(buttons[button]), state)
	}
}

func (ps *peerSession) injectText(text string, p *portalInput) {
	if p == blockedPortalInput || ps.rootCtx.Err() != nil || ps.portal.Load() != p || ps.probing.Load() || ps.standby.Load() {
		return
	}
	if p == nil {
		InjectText(text)
		return
	}
	for _, r := range text {
		if ps.rootCtx.Err() != nil || ps.portal.Load() != p || ps.probing.Load() || ps.standby.Load() {
			return
		}
		sym := uint32(r)
		switch {
		case r == '\n':
			sym = 0xff0d
		case r == '\t':
			sym = 0xff09
		case r < 32:
			continue
		case r > 255:
			sym |= 0x1000000
		}
		p.send('K', float64(sym), 1)
		p.send('K', float64(sym), 0)
	}
}
