package hostagent

import "sync"

// A zero virtual key denotes a mouse button, including button zero.
type heldControl struct {
	vk     uint16
	button int
	portal *portalInput
}

func (c heldControl) inject(down bool) {
	if c.portal != nil {
		c.portal.press(c.vk, c.button, down)
		return
	}
	if c.vk != 0 {
		InjectKey(c.vk, down)
	} else {
		InjectMouseButton(c.button, down)
	}
}

// Serialize the ownership change with the OS event. The last release must
// not race a new press, even when a replacement reuses a signaling ID.
type heldInputs struct {
	mu     sync.Mutex
	owners map[heldControl]map[*peerSession]bool
	send   func(heldControl, bool)
}

func (h *heldInputs) set(ps *peerSession, control heldControl, down bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ps.rootCtx == nil || ps.rootCtx.Err() != nil || ps.standby.Load() || ps.probing.Load() || ps.headless {
		return
	}
	control.portal = ps.portal.Load()
	if control.portal == blockedPortalInput {
		return
	}
	if !down {
		h.releaseLocked(ps, control)
		return
	}
	if h.owners == nil {
		h.owners = make(map[heldControl]map[*peerSession]bool)
	}
	owners := h.owners[control]
	if owners == nil {
		owners = make(map[*peerSession]bool)
		h.owners[control] = owners
	}
	// Keep keyboard auto-repeat, but never synthesize a second mouse click.
	if len(owners) == 0 || owners[ps] && control.vk != 0 {
		h.send(control, true)
	}
	owners[ps] = true
}

func (h *heldInputs) releaseLocked(ps *peerSession, control heldControl) {
	owners := h.owners[control]
	if !owners[ps] {
		return
	}
	delete(owners, ps)
	if len(owners) == 0 {
		delete(h.owners, control)
		h.send(control, false)
	}
}

// The returning relay inherits releases for a warm direct route that
// still owns held inputs. Never replay a click or a key already released
// during disconnect. The caller has put the old route into standby.
func (h *heldInputs) transfer(from, to *peerSession) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for control, owners := range h.owners {
		if !owners[from] {
			continue
		}
		if control.portal != nil || to.portal.Load() != nil || to.rootCtx == nil || to.rootCtx.Err() != nil || to.standby.Load() || to.headless || to.probing.Load() {
			h.releaseLocked(from, control)
			continue
		}
		owners[to] = true
		delete(owners, from)
	}
}

// Detach only this capture generation. A late encoder shutdown must not
// revoke input belonging to an already connected replacement.
func (h *heldInputs) endPortal(ps *peerSession, old *portalInput) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ps.gamepadMu.Lock()
	if ps.portal.CompareAndSwap(old, blockedPortalInput) {
		ps.resetGamepadSlotsLocked(0, true)
	}
	ps.gamepadMu.Unlock()
	for c := range h.owners {
		if c.portal == old {
			h.releaseLocked(ps, c)
		}
	}
}

func (h *heldInputs) release(ps *peerSession) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for control := range h.owners {
		h.releaseLocked(ps, control)
	}
}

// Reset platform tracking only when a replacement hasn't begun injecting.
func (h *heldInputs) resetIdle() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.owners) == 0 {
		ResetInputState()
	}
}
