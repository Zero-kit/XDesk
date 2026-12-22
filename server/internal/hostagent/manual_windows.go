package hostagent

import (
	"log"
	"strconv"
	"time"

	"xdesk/server/internal/messages"
)

func (a *Agent) windowsExtension(ps *peerSession, width, height, hz int, add bool) {
	m := &a.extension // caller owns m.mu
	notify := func(key string, args ...string) {
		msg, _ := messages.Marshal(map[string]any{"type": "gp.notice", "message": key, "message_args": args})
		a.sendCtrlJSON(ps, msg)
	}
	if displays, valid := displaySnapshot(); !valid || len(displays) == 0 {
		notify("extend_no_primary")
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
			if d.IsVirtual && !d.IsMain && d.ID != m.automatic {
				a.selectOutput(ps, d.ID)
				return
			}
		}
	}
	notify("extend_starting")
	displayTransition.Store(true)
	defer displayTransition.Store(false)
	id, failure := createExtension(width, height, hz)
	if id == 0 {
		notify(failure)
		return
	}
	var topologyCheck topology
	for i := 0; i < 60 && ps.rootCtx.Err() == nil; i++ {
		ds, valid := displaySnapshot()
		if topologyCheck.stable(time.Now(), 0, ds, valid) {
			for _, d := range ds {
				if d.ID != id || d.IsMain {
					continue
				}
				if m.manual == nil {
					m.manual = make(map[uint32]*peerSession)
				}
				m.manual[id] = ps
				ps.manualDisplays.Store(id, true)
				a.selectOutput(ps, id)
				notify("extend_ready_mode", strconv.Itoa(d.Width), strconv.Itoa(d.Height), strconv.Itoa(d.RefreshRate))
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.Printf("[display] no stable independent output %d", id)
	closeExtension(id)
	waitForWindowsLayout()
	notify("extend_failed")
	a.sendDisplayList(ps)
	return
}

func setManualMode(id uint32, width, height, hz int) bool {
	for _, d := range windowsAdapters() {
		if d.ownedID == id && d.attached {
			return requestVirtualMode(d.name, width, height, hz)
		}
	}
	return false
}
