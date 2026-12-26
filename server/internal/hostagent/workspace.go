package hostagent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"xdesk/server/internal/messages"
)

// Only the host supplies launch targets. Network messages carry an opaque ID.
type launchEntry struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	target string
}

func launchCatalog(raw string) []launchEntry {
	var local []struct{ Name, Kind, Target string }
	entries := []launchEntry{}
	seen := make(map[string]bool)
	if json.Unmarshal([]byte(raw), &local) != nil {
		return entries
	}
	for _, item := range local {
		name, target := strings.TrimSpace(item.Name), strings.TrimSpace(item.Target)
		if name == "" || len(name) > 160 || target == "" || strings.ContainsRune(target, 0) {
			continue
		}
		switch item.Kind {
		case "steam":
			id, err := strconv.ParseUint(target, 10, 32)
			if err != nil || id == 0 || strconv.FormatUint(id, 10) != target {
				continue
			}
		case "app":
			if !filepath.IsAbs(target) || strings.HasPrefix(target, "//") || strings.HasPrefix(target, `\\`) {
				continue
			}
			if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(target), ".exe") {
				continue
			}
		default:
			continue
		}
		hash := sha256.Sum256([]byte(item.Kind + "\x00" + target))
		id := fmt.Sprintf("%x", hash[:12])
		if seen[id] {
			continue
		}
		seen[id] = true
		entries = append(entries, launchEntry{id, name, item.Kind, target})
		if len(entries) >= 32 {
			break
		}
	}
	return entries
}

func (a *Agent) sendWorkspace(ps *peerSession) {
	raw, _ := json.Marshal(map[string]any{"type": "workspace.list", "apps": launchCatalog(a.cfg.Launchers), "displays": wireDisplays(ListDisplays()), "extend": runtime.GOOS == "windows" || runtime.GOOS == "darwin"})
	a.sendCtrlJSON(ps, raw)
}

func (a *Agent) launchApp(ps *peerSession, id string) {
	var args []string
	message, ok := "app_denied", false
	for _, entry := range launchCatalog(a.cfg.Launchers) {
		if entry.ID != id {
			continue
		}
		if entry.Kind == "app" {
			if _, err := os.Stat(entry.target); err != nil {
				message = "app_missing"
				break
			}
		}
		if err := launchLocal(entry); err != nil {
			message = "app_failed"
		} else {
			ok = true
			message = "app_requested"
			args = []string{entry.Name}
		}
		break
	}
	if ok {
		a.auditTool(ps, "app.start")
	} else {
		a.auditTool(ps, "app.failed")
	}
	b, _ := messages.Marshal(map[string]any{"type": "app.result", "id": id, "ok": ok, "message": message, "message_args": args})
	a.sendCtrlJSON(ps, b)
}

// Only remove a display created for these sessions, never an existing monitor.
type extensionManager struct {
	mu        sync.Mutex
	closed    bool
	owned     uint32
	automatic uint32
	users     map[*peerSession]bool
	// A Windows session that requested a temporary desktop can switch away
	// without destroying the tab. Only active selections override hotplug routing.
	owners map[*peerSession]bool
	manual map[uint32]*peerSession
}

func (m *extensionManager) transferDisplays(from, to *peerSession) bool {
	changed := false
	for id, owner := range m.manual {
		if owner == from {
			m.manual[id] = to
			from.manualDisplays.Delete(id)
			to.manualDisplays.Store(id, true)
			changed = true
		}
	}
	if m.users[from] {
		delete(m.users, from)
		m.users[to] = true
	}
	if m.owners[from] {
		delete(m.owners, from)
		m.owners[to] = true
	}
	return changed
}

func (a *Agent) moveHandoverDisplays(ps *peerSession, promote bool) bool {
	m := &a.extension
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || ps.rootCtx.Err() != nil {
		return false
	}
	if promote {
		from := ps.handoverFrom
		if from == nil {
			return false
		}
		movedFromCandidate := false
		if previous := from.handoverTo; previous != nil && previous != ps {
			movedFromCandidate = m.transferDisplays(previous, ps)
		}
		from.handoverTo = ps
		return m.transferDisplays(from, ps) || movedFromCandidate
	}
	from := ps.handoverTo
	if from == nil {
		return false
	}
	ps.handoverTo = nil
	// The candidate may still be shutting down. Release its gamepad slots
	// before the relay can replay held input on the same virtual devices.
	from.standby.Store(true)
	a.inputs.transfer(from, ps)
	from.resetGamepads()
	return m.transferDisplays(from, ps)
}

// Only explicit selections retain a wireless extension. Sessions temporarily
// routed there during an unplug must move back when the physical display returns.
func (m *extensionManager) retain(ps *peerSession, id uint32) {
	if id == 0 || id != m.owned {
		delete(m.users, ps)
		return
	}
	if m.users == nil {
		m.users = make(map[*peerSession]bool)
	}
	m.users[ps] = true
}

func (m *extensionManager) inUse() bool { return len(m.users) > 0 || len(m.owners) > 0 }

func (m *extensionManager) pin(ps *peerSession) {
	if m.owners == nil {
		m.owners = make(map[*peerSession]bool)
	}
	m.owners[ps] = true
}

func (a *Agent) selectDisplay(ps *peerSession, id uint32) {
	m := &a.extension
	m.mu.Lock()
	defer m.mu.Unlock()
	if ps.rootCtx.Err() != nil || m.closed {
		return
	}
	for _, d := range ListDisplays() {
		if d.ID == id || id == 0 && d.IsMain {
			m.retain(ps, d.ID)
			a.selectOutput(ps, d.ID)
			return
		}
	}
	a.sendDisplayList(ps)
}

// Keep relay reads and heartbeats running while Windows enumerates the adapter.
func (a *Agent) requestExtension(ps *peerSession, w, h int) {
	a.requestExtensionMode(ps, w, h, 0, false, "")
}

func (a *Agent) requestExtensionMode(ps *peerSession, w, h, hz int, add bool, requestID string) {
	a.runDisplayOperation(ps, requestID, func() {
		if runtime.GOOS != "windows" {
			a.extendDisplay(ps, w, h)
			return
		}
		m := &a.extension
		m.mu.Lock()
		defer m.mu.Unlock()
		if !m.closed && ps.rootCtx.Err() == nil {
			a.windowsExtension(ps, w, h, hz, add)
		}
	})
}

func (a *Agent) runDisplayOperation(ps *peerSession, requestID string, operation func()) {
	finish := func() {
		if requestID != "" {
			packet, _ := json.Marshal(map[string]any{"type": "display.operation_done", "id": requestID})
			ps.sendControl(ps.rootCtx, packet, false, true)
		}
	}
	if !ps.extending.CompareAndSwap(false, true) {
		packet, _ := messages.Marshal(map[string]any{"type": "gp.notice", "message": "extend_busy"})
		a.sendCtrlJSON(ps, packet)
		finish()
		return
	}
	go func() {
		defer finish()
		defer ps.extending.Store(false)
		operation()
	}()
}

func (a *Agent) extendDisplay(ps *peerSession, width, height int) {
	m := &a.extension
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || ps.rootCtx.Err() != nil {
		return
	}
	notify := func(text string, args ...string) {
		b, _ := messages.Marshal(map[string]any{"type": "gp.notice", "message": text, "message_args": args})
		a.sendCtrlJSON(ps, b)
	}
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		notify("extend_unsupported")
		return
	}
	if m.automatic != 0 {
		notify("extend_no_primary")
		return
	}
	width, height = extensionSize(width, height)
	id := m.owned
	if id == 0 {
		displays := ListDisplays()
		mainVirtual := false
		for _, d := range displays {
			if d.IsVirtual {
				if !d.IsMain {
					id = d.ID
					break
				}
				mainVirtual = true
			}
		}
		if id == 0 && (mainVirtual || len(displays) == 0) {
			notify("extend_no_primary")
			return
		}
	}
	if id == 0 {
		notify("extend_starting")
		if runtime.GOOS == "windows" {
			displayTransition.Store(true)
			defer displayTransition.Store(false)
		}
		var failure string
		id, failure = createExtension(width, height, a.cfg.virtualHz())
		if id == 0 {
			log.Printf("[display] extension creation failed: %s", failure)
			notify(failure)
			a.sendDisplayList(ps)
			return
		}
		m.owned = id
	}
	if id != 0 {
		var topologyCheck topology
		attempts := 20
		if runtime.GOOS == "windows" {
			attempts = 60
		}
		for i := 0; i < attempts; i++ {
			if ps.rootCtx.Err() != nil {
				break
			}
			ds, valid := displaySnapshot()
			if runtime.GOOS == "windows" && !topologyCheck.stable(time.Now(), 0, ds, valid) {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			for _, d := range ds {
				if d.ID == id && !d.IsMain {
					if runtime.GOOS == "windows" && id == m.owned {
						m.pin(ps)
					}
					log.Printf("[display] selected extension id=%d size=%dx%d refresh=%d", id, d.Width, d.Height, d.RefreshRate)
					m.retain(ps, id)
					a.selectOutput(ps, id)
					notify("extend_ready", strconv.Itoa(d.Width), strconv.Itoa(d.Height))
					return
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if m.owned != 0 && !m.inUse() {
		log.Printf("[display] no stable independent output for id=%d, rolling back: %+v", id, ListDisplays())
		SetVirtualDisplay(false, 0, 0, 0)
		m.owned = 0
	}
	notify("extend_failed")
	a.sendDisplayList(ps)
}

// Mobile clients can use the existing shortcut channel without replacing the native library.
func extensionShortcut(combo string) (int, int, bool) {
	if combo == "xdesk.extend" {
		return 1920, 1080, true
	}
	size, ok := strings.CutPrefix(combo, "xdesk.extend.")
	if !ok {
		return 0, 0, false
	}
	rawW, rawH, ok := strings.Cut(size, ".")
	w, e1 := strconv.Atoi(rawW)
	h, e2 := strconv.Atoi(rawH)
	return w, h, ok && e1 == nil && e2 == nil
}

func extensionSize(w, h int) (int, int) {
	if w < 640 || h < 480 || w > 7680 || h > 7680 {
		return 1920, 1080
	}
	if longest := max(w, h); longest > 3840 {
		w, h = w*3840/longest, h*3840/longest
	}
	return w &^ 1, h &^ 1
}

func TestLocalLauncher(raw string) error {
	items := launchCatalog(raw)
	if len(items) != 1 {
		return fmt.Errorf("%s", hostText("请选择一个有效应用", "Choose a valid app"))
	}
	return launchLocal(items[0])
}

func supportedExtensionMode(w, h, hz int) bool {
	return w >= 640 && w <= 7680 && h >= 480 && h <= 7680 && hz >= 24 && hz <= 360
}

func (a *Agent) configureExtension(ps *peerSession, id uint32, w, h, hz int) {
	m := &a.extension
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || ps.rootCtx.Err() != nil {
		return
	}
	notify := func(key string, args ...string) {
		msg, _ := messages.Marshal(map[string]any{"type": "gp.notice", "message": key, "message_args": args})
		a.sendCtrlJSON(ps, msg)
	}
	if (m.manual[id] == nil && (runtime.GOOS != "windows" || m.automatic != id || id == 0)) || !supportedExtensionMode(w, h, hz) {
		notify("extend_mode_unavailable")
		return
	}
	displayTransition.Store(true)
	defer displayTransition.Store(false)
	if !setManualMode(id, w, h, hz) {
		notify("extend_mode_unavailable")
		return
	}
	var check topology
	for attempt := 0; attempt < 30; attempt++ {
		displays, valid := displaySnapshot()
		if check.stable(time.Now(), 0, displays, valid) {
			for _, d := range displays {
				if d.ID != id {
					continue
				}
				for _, viewer := range a.displayPeers() {
					viewer.capLock.Lock()
					active := viewer.activeDisplayID
					viewer.capLock.Unlock()
					if active == id {
						a.selectOutput(viewer, id)
					} else {
						a.sendDisplaySnapshot(viewer, displays)
					}
				}
				notify("extend_mode_changed", strconv.Itoa(d.Width), strconv.Itoa(d.Height), strconv.Itoa(d.RefreshRate))
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	notify("extend_mode_unconfirmed")
	a.sendDisplayList(ps)
}

func remainingDisplay(displays []DisplayInfo, removed uint32) uint32 {
	if primary := physicalTarget(displays, removed); primary != 0 {
		return primary
	}
	for _, display := range displays {
		if display.ID != 0 && display.ID != removed && display.IsMain {
			return display.ID
		}
	}
	for _, display := range displays {
		if display.ID != 0 && display.ID != removed {
			return display.ID
		}
	}
	return 0
}

func (a *Agent) removeExtension(ps *peerSession, id uint32) {
	m := &a.extension
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || ps.rootCtx.Err() != nil {
		return
	}
	notify := func(key string) {
		msg, _ := messages.Marshal(map[string]any{"type": "gp.notice", "message": key})
		a.sendCtrlJSON(ps, msg)
	}
	auto := runtime.GOOS == "windows" && id != 0 && m.automatic == id
	if !auto && m.manual[id] != ps {
		notify("extend_remove_owner")
		return
	}
	displays, valid := displaySnapshot()
	target := remainingDisplay(displays, id)
	if !valid || !hasDisplay(displays, id) || target == 0 {
		notify("extend_remove_no_primary")
		return
	}
	displayTransition.Store(true)
	defer displayTransition.Store(false)
	for _, viewer := range a.displayPeers() {
		viewer.capLock.Lock()
		active := viewer.activeDisplayID
		viewer.capLock.Unlock()
		if active == id {
			a.selectOutput(viewer, target)
		}
	}
	// Output selection can take time. Validate the fallback again immediately
	// before closing the software device.
	if latest, valid := displaySnapshot(); !valid || !hasDisplay(latest, target) || !hasDisplay(latest, id) {
		notify("extend_remove_no_primary")
		return
	}
	if auto {
		SetVirtualDisplay(false, 0, 0, 0)
		m.automatic = 0
	} else {
		closeExtension(id)
		delete(m.manual, id)
		ps.manualDisplays.Delete(id)
	}
	notify("extend_removed")
}
