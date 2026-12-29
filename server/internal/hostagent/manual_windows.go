package hostagent

import (
	"log"
	"strconv"
)

func (a *Agent) windowsExtension(ps *peerSession, width, height, hz int, add bool) {
	op := a.beginDisplayMutation(ps)
	if op == nil {
		return
	}
	m := &a.extension
	defer m.finishMutation(op)
	m.mu.Lock()
	automatic := m.automatic
	m.mu.Unlock()
	if displays, valid := displaySnapshot(); !valid || len(displays) == 0 {
		a.displayNotice(ps, "extend_no_primary")
		return
	}
	if width == 0 && height == 0 {
		width, height = a.cfg.VirtualDisplayWidth, a.cfg.VirtualDisplayHeight
	}
	if width < 640 || height < 480 || width > 7680 || height > 7680 {
		width, height = 1920, 1080
	}
	if hz < 24 || hz > 360 {
		hz = a.cfg.virtualHz()
	}
	if !add {
		for _, d := range ListDisplays() {
			if d.IsVirtual && !d.IsMain && d.ID != automatic {
				a.selectDisplay(ps, d.ID)
				return
			}
		}
	}
	a.displayNotice(ps, "extend_starting")
	if op.ctx.Err() != nil {
		return
	}
	displayTransition.Store(true)
	defer displayTransition.Store(false)
	id, failure := createExtension(op.ctx, width, height, hz)
	if id == 0 {
		a.displayNotice(ps, failure)
		return
	}
	m.mu.Lock()
	op.pending = id
	m.mu.Unlock()
	d, displays, ok := awaitStableDisplay(op.ctx, id, 60, true, true)
	m.mu.Lock()
	if ok && !m.closed && op.ctx.Err() == nil {
		if m.manual == nil {
			m.manual = make(map[uint32]*peerSession)
		}
		op.pending = 0
		m.manual[id] = ps
		ps.manualDisplays.Store(id, true)
		a.selectOutput(ps, id, displays)
		m.mu.Unlock()
		a.displayNotice(ps, "extend_ready_mode", strconv.Itoa(d.Width), strconv.Itoa(d.Height), strconv.Itoa(d.RefreshRate))
		return
	}
	m.mu.Unlock()
	log.Printf("[display] no stable independent output %d", id)
	closeExtension(id)
	waitForWindowsLayout(op.ctx)
	a.displayNotice(ps, "extend_failed")
	a.sendDisplayList(ps)
}

func setManualMode(id uint32, width, height, hz int) bool {
	for _, d := range windowsAdapters() {
		if d.ownedID == id && d.attached {
			return requestVirtualMode(d.name, width, height, hz)
		}
	}
	return false
}
