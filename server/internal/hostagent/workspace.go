package hostagent

import (
	"context"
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

	"xdesk/server/internal/hostagent/hostlang"
	"xdesk/server/internal/hostagent/retry"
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
	owners    map[*peerSession]bool
	manual    map[uint32]*peerSession
	operation *displayMutation
}

// A topology mutation excludes other hardware writes and hotplug recovery.
// Reading stable outputs and handing off ownership can continue while it waits.
type displayMutation struct {
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	pending uint32 // guarded by extensionManager.mu
}

func (a *Agent) beginDisplayMutation(ps *peerSession) *displayMutation {
	m := &a.extension
	m.mu.Lock()
	if m.closed || ps.rootCtx.Err() != nil {
		m.mu.Unlock()
		return nil
	}
	if m.operation != nil {
		m.mu.Unlock()
		a.displayNotice(ps, "extend_busy")
		return nil
	}
	ctx, cancel := context.WithCancel(ps.rootCtx)
	op := &displayMutation{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	m.operation = op
	m.mu.Unlock()
	return op
}

func (m *extensionManager) finishMutation(op *displayMutation) {
	op.cancel()
	m.mu.Lock()
	m.operation = nil
	close(op.done)
	m.mu.Unlock()
}

func (a *Agent) displayNotice(ps *peerSession, key string, args ...string) {
	msg, _ := messages.Marshal(map[string]any{"type": "gp.notice", "message": key, "message_args": args})
	a.sendCtrlJSON(ps, msg)
}

func awaitStableDisplay(ctx context.Context, id uint32, attempts int, requireStable, independent bool) (DisplayInfo, []DisplayInfo, bool) {
	var check topology
	for i := 0; i < attempts && ctx.Err() == nil; i++ {
		displays, valid := displaySnapshot()
		if valid && (!requireStable || check.stable(time.Now(), 0, displays, valid)) {
			for _, d := range displays {
				if d.ID == id && (!independent || !d.IsMain) && ctx.Err() == nil {
					return d, displays, true
				}
			}
		} else if requireStable && !valid {
			check = topology{}
		}
		if !retry.Wait(ctx, 100*time.Millisecond) {
			break
		}
	}
	return DisplayInfo{}, nil, false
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
	a.refreshDisplayPower()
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
	displays := ListDisplays()
	for _, d := range displays {
		if d.ID == id || id == 0 && d.IsMain {
			if m.operation != nil && d.ID == m.operation.pending {
				break
			}
			m.retain(ps, d.ID)
			a.selectOutput(ps, d.ID, displays)
			return
		}
	}
	a.sendDisplaySnapshot(ps, displays)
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
		a.windowsExtension(ps, w, h, hz, add)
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
	if runtime.GOOS != "darwin" {
		a.displayNotice(ps, "extend_unsupported")
		return
	}
	op := a.beginDisplayMutation(ps)
	if op == nil {
		return
	}
	m := &a.extension
	defer m.finishMutation(op)
	m.mu.Lock()
	id, automatic := m.owned, m.automatic
	m.mu.Unlock()
	if automatic != 0 {
		a.displayNotice(ps, "extend_no_primary")
		return
	}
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
			a.displayNotice(ps, "extend_no_primary")
			return
		}
	}
	if id == 0 {
		a.displayNotice(ps, "extend_starting")
		if op.ctx.Err() != nil {
			return
		}
		width, height = extensionSize(width, height)
		var failure string
		id, failure = createExtension(op.ctx, width, height, a.cfg.virtualHz())
		if id == 0 {
			log.Printf("[display] extension creation failed: %s", failure)
			a.displayNotice(ps, failure)
			a.sendDisplayList(ps)
			return
		}
		m.mu.Lock()
		m.owned, op.pending = id, id
		m.mu.Unlock()
	}
	d, displays, ok := awaitStableDisplay(op.ctx, id, 20, false, true)
	m.mu.Lock()
	if ok && !m.closed && op.ctx.Err() == nil {
		op.pending = 0
		m.retain(ps, id)
		a.selectOutput(ps, id, displays)
		m.mu.Unlock()
		a.displayNotice(ps, "extend_ready", strconv.Itoa(d.Width), strconv.Itoa(d.Height))
		return
	}
	rollback := m.owned == id && !m.inUse()
	if rollback {
		m.owned = 0
	}
	m.mu.Unlock()
	if rollback {
		log.Printf("[display] no stable independent output for id=%d, rolling back", id)
		SetVirtualDisplay(false, 0, 0, 0)
	}
	a.displayNotice(ps, "extend_failed")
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
		return fmt.Errorf("%s", hostlang.Text("请选择一个有效应用", "Choose a valid app"))
	}
	return launchLocal(items[0])
}

func supportedExtensionMode(w, h, hz int) bool {
	return w >= 640 && w <= 7680 && h >= 480 && h <= 7680 && hz >= 24 && hz <= 360
}

func (a *Agent) configureExtension(ps *peerSession, id uint32, w, h, hz int) {
	op := a.beginDisplayMutation(ps)
	if op == nil {
		return
	}
	m := &a.extension
	defer m.finishMutation(op)
	m.mu.Lock()
	available := m.manual[id] != nil || (runtime.GOOS == "windows" && m.automatic == id && id != 0)
	m.mu.Unlock()
	if !available || !supportedExtensionMode(w, h, hz) {
		a.displayNotice(ps, "extend_mode_unavailable")
		return
	}
	displayTransition.Store(true)
	defer displayTransition.Store(false)
	if op.ctx.Err() != nil || !setManualMode(id, w, h, hz) {
		a.displayNotice(ps, "extend_mode_unavailable")
		return
	}
	d, displays, ok := awaitStableDisplay(op.ctx, id, 30, true, false)
	if !ok {
		a.displayNotice(ps, "extend_mode_unconfirmed")
		a.sendDisplayList(ps)
		return
	}
	for _, viewer := range a.displayPeers() {
		m.mu.Lock()
		if m.closed || op.ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		viewer.capLock.Lock()
		active := viewer.activeDisplayID
		viewer.capLock.Unlock()
		if active == id {
			a.selectOutput(viewer, id, displays)
		}
		m.mu.Unlock()
		if active != id {
			a.sendDisplaySnapshot(viewer, displays)
		}
	}
	a.displayNotice(ps, "extend_mode_changed", strconv.Itoa(d.Width), strconv.Itoa(d.Height), strconv.Itoa(d.RefreshRate))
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
	if m.operation != nil {
		m.mu.Unlock()
		a.displayNotice(ps, "extend_busy")
		return
	}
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
			a.selectOutput(viewer, target, displays)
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
