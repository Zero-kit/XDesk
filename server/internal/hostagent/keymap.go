package hostagent

import (
	"os"
	"runtime"
	"strings"
	"sync/atomic"
)

// On Wayland, block all input until this peer has an explicit grant. A
// pending, rejected or closed portal must never fall through to XTest.
var blockedPortalInput = &portalInput{send: func(byte, float64, float64) {}}

func isLinuxWayland() bool {
	return runtime.GOOS == "linux" && (os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland"))
}

// Windows virtual key → XKB keysym. Shared by XTest and RemoteDesktop
// portals. Use the unshifted symbol and send modifier keys independently.
func linuxKeysym(vk uint16) uint32 {
	switch {
	case vk >= 'A' && vk <= 'Z':
		return uint32(vk + 32)
	case vk >= '0' && vk <= '9':
		return uint32(vk)
	case vk >= 0x60 && vk <= 0x69:
		return uint32(vk - 0x60 + 0xffb0)
	case vk >= 0x70 && vk <= 0x87:
		return uint32(vk - 0x70 + 0xffbe)
	case vk < 256:
		return linuxSymbols[vk]
	}
	return 0
}

var linuxSymbols = [256]uint32{
	0x08: 0xff08, 0x09: 0xff09, 0x0d: 0xff0d, // Backspace, Tab, Return
	0x10: 0xffe1, 0x11: 0xffe3, 0x12: 0xffe9, 0x13: 0xff13, 0x14: 0xffe5,
	0x1b: 0xff1b, 0x20: ' ',
	0x21: 0xff55, 0x22: 0xff56, 0x23: 0xff57, 0x24: 0xff50,
	0x25: 0xff51, 0x26: 0xff52, 0x27: 0xff53, 0x28: 0xff54,
	0x2c: 0xff61, 0x2d: 0xff63, 0x2e: 0xffff, // Print, Insert, Delete
	0x5b: 0xffeb, 0x5c: 0xffec, 0x5d: 0xff67,
	0x6a: 0xffaa, 0x6b: 0xffab, 0x6c: 0xffac, 0x6d: 0xffad, 0x6e: 0xffae, 0x6f: 0xffaf,
	0x90: 0xff7f, 0x91: 0xff14, 0xa0: 0xffe1, 0xa1: 0xffe2, 0xa2: 0xffe3, 0xa3: 0xffe4, 0xa4: 0xffe9, 0xa5: 0xffea,
	0xba: ';', 0xbb: '=', 0xbc: ',', 0xbd: '-', 0xbe: '.', 0xbf: '/', 0xc0: 0x60,
	0xdb: '[', 0xdc: 0x5c, 0xdd: ']', 0xde: 0x27, 0xe2: '<',
}

// Bind permissions to the specific portal session. An ungranted input
// must not reach an unrelated XWayland root or another viewer.
type portalInput struct {
	setFPS         func(int) bool // nonblocking, called with peer.capLock held
	cursor         func() cursorObservation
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
		if sym := linuxKeysym(vk); sym != 0 {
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
