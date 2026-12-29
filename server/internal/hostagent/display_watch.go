package hostagent

import (
	"context"
	"log"
	"reflect"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/product"
)

var displayTransition atomic.Bool

type firstFrameKey struct{}

func frameLatch(ctx context.Context) *atomic.Bool {
	f, _ := ctx.Value(firstFrameKey{}).(*atomic.Bool)
	return f
}

func (c Config) virtualHz() int {
	if c.VirtualDisplayHz == 60 || c.VirtualDisplayHz == 120 {
		return c.VirtualDisplayHz
	}
	return product.VirtualHz
}

type topology struct {
	epoch    uint64
	displays []DisplayInfo
	since    time.Time
}

func (t *topology) stable(now time.Time, epoch uint64, ds []DisplayInfo, ok bool) bool {
	if !ok {
		*t = topology{}
		return false
	}
	if t.since.IsZero() || epoch != t.epoch || !reflect.DeepEqual(ds, t.displays) {
		*t = topology{epoch, slices.Clone(ds), now}
		return false
	}
	return now.Sub(t.since) >= 750*time.Millisecond
}

func physicalTarget(ds []DisplayInfo, owned uint32) uint32 {
	var target uint32
	for _, d := range ds {
		if d.ID != 0 && d.ID != owned && !d.IsVirtual && (target == 0 || d.IsMain) {
			target = d.ID
		}
	}
	return target
}

func (a *Agent) watchDisplays(parent context.Context) func() {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		stop := displayEvents()
		defer stop()
		watch := newDisplayWatch(a)
		watch.set = func(enabled bool, w, h, hz int) uint32 {
			return setWatchedVirtualDisplay(ctx, enabled, w, h, hz)
		}
		defer watch.close()
		if runtime.GOOS == "darwin" {
			defer func() {
				if !a.captures.drain(3 * time.Second) {
					log.Print("[capture] native shutdown deadline exceeded")
				}
			}()
		}
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				watch.poll(time.Now())
			}
		}
	}()
	return func() { cancel(); <-done }
}

type displayWatch struct {
	agent *Agent
	topology
	nextPoll, retry, deadline time.Time
	announced                 []DisplayInfo
	snapshot                  func() ([]DisplayInfo, bool)
	set                       func(bool, int, int, int) uint32
	epochNow                  func() uint64
	switchTo                  func(*peerSession, uint32)
}

func newDisplayWatch(a *Agent) *displayWatch {
	return &displayWatch{
		agent: a, snapshot: displaySnapshot, set: SetVirtualDisplay, epochNow: displayEpoch,
		switchTo: func(ps *peerSession, id uint32) { a.switchDisplayLocked(ps, id, nil, false) },
	}
}

func (w *displayWatch) close() {
	m := &w.agent.extension
	m.mu.Lock()
	m.closed = true
	if op := m.operation; op != nil {
		op.cancel()
		m.mu.Unlock()
		<-op.done
		m.mu.Lock()
	}
	defer m.mu.Unlock()
	w.release(m)
}

func (w *displayWatch) release(m *extensionManager) {
	if m.owned != 0 || m.automatic != 0 {
		w.set(false, 0, 0, 0)
	}
	for id := range m.manual {
		closeExtension(id)
	}
	m.manual = nil
	m.owned, m.automatic = 0, 0
	m.users = nil
	m.owners = nil
	for _, ps := range w.agent.displayPeers() {
		ps.switchLock.Lock()
		ps.migratingFrom = 0
		ps.switchLock.Unlock()
	}
	w.topology = topology{}
	w.deadline, w.retry, w.nextPoll = time.Time{}, time.Time{}, time.Time{}
}

func (w *displayWatch) poll(now time.Time) {
	epoch := w.epochNow()
	if epoch == w.epoch && now.Before(w.nextPoll) {
		return
	}
	a := w.agent
	m := &a.extension
	// Serialize snapshots with manual extension creation, selection and removal.
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.operation != nil {
		return
	}
	if !a.cfg.AutoVirtualDisplay && !a.cfg.VirtualDisplay && m.owned == 0 && len(m.manual) == 0 && len(a.displayPeers()) == 0 {
		return
	}
	ds, ok := w.snapshot()
	changed := !w.since.IsZero() && ok && !reflect.DeepEqual(w.displays, ds)
	if changed {
		w.retry = time.Time{}
	}
	if !w.stable(now, epoch, ds, ok && epoch == w.epochNow()) {
		w.deadline, w.nextPoll = time.Time{}, time.Time{}
		return
	}
	w.nextPoll = now.Add(time.Second)
	if !reflect.DeepEqual(w.announced, ds) {
		w.announced = slices.Clone(ds)
		for _, ps := range a.displayPeers() {
			a.sendDisplaySnapshot(ps, ds)
		}
	}
	for ps := range m.users {
		if ps.rootCtx.Err() != nil {
			delete(m.users, ps)
		}
	}
	for ps := range m.owners {
		if ps.rootCtx.Err() != nil {
			delete(m.owners, ps)
		}
	}
	// Keep an extension while its requesting session is connected or another
	// viewer is actively using it. A hotplug migration runs before removal.
	for id, owner := range m.manual {
		if owner.rootCtx.Err() == nil || remainingDisplay(ds, id) == 0 {
			continue
		}
		used := false
		for _, ps := range a.displayPeers() {
			ps.capLock.Lock()
			active := ps.activeDisplayID
			ps.capLock.Unlock()
			if active == id {
				used = true
				break
			}
		}
		if used {
			continue
		}
		closeExtension(id)
		delete(m.manual, id)
		owner.manualDisplays.Delete(id)
		w.topology = topology{}
		w.nextPoll = time.Time{}
		return
	}
	owned := m.automatic
	if m.owned != 0 {
		owned = m.owned
	}
	if owned != 0 && !hasDisplay(ds, owned) {
		// Allow the OS to attach a newly created output before declaring it lost.
		if now.Sub(w.since) >= 5*time.Second {
			w.release(m)
		}
		return
	}
	target := physicalTarget(ds, owned)
	if owned == 0 {
		if a.cfg.VirtualDisplay || (a.cfg.AutoVirtualDisplay && len(ds) == 0) {
			if now.Before(w.retry) {
				return
			}
			fresh, valid := w.snapshot()
			if !valid || epoch != w.epochNow() || !reflect.DeepEqual(ds, fresh) {
				w.topology = topology{}
				return
			}
			width, height := a.cfg.VirtualDisplayWidth, a.cfg.VirtualDisplayHeight
			if width <= 0 || height <= 0 {
				width, height = product.VirtualWidth, product.VirtualHeight
			}
			m.automatic = w.set(true, width, height, a.cfg.virtualHz())
			if m.automatic == 0 {
				log.Print("[display] virtual output unavailable, retrying in 30s")
				w.retry = now.Add(30 * time.Second)
			} else {
				w.topology = topology{}
			}
			w.nextPoll = time.Time{}
			return
		}
		// A different physical monitor may still be connected after unplug.
		if target == 0 && len(ds) > 0 {
			target = ds[0].ID
		}
		if target != 0 {
			w.routeCaptures(ds, target, 0, false)
		}
		return
	}
	if a.cfg.VirtualDisplay && m.automatic != 0 {
		return
	}
	if target == 0 {
		if m.owned != 0 && !m.inUse() {
			if !a.cfg.AutoVirtualDisplay {
				w.release(m)
				return
			}
			// Reuse the only remaining screen instead of tearing it down and recreating it.
			m.automatic, m.owned = owned, 0
		}
		w.routeCaptures(ds, owned, 0, false)
		return
	}
	if now.Before(w.retry) {
		return
	}
	a.displayRoute.Lock()
	defer a.displayRoute.Unlock()
	if !w.routeCaptures(ds, target, owned, false) {
		w.nextPoll = time.Time{}
		if w.deadline.IsZero() {
			w.deadline = now.Add(6 * time.Second)
		} else if !now.Before(w.deadline) {
			w.routeCaptures(ds, owned, target, true)
			w.retry = now.Add(10 * time.Second)
			w.deadline = time.Time{}
		}
		return
	}
	w.deadline = time.Time{}
	if m.inUse() {
		return
	}
	fresh, valid := w.snapshot()
	if valid && w.epochNow() == epoch && reflect.DeepEqual(ds, fresh) {
		w.release(m)
		for _, ps := range a.displayPeers() {
			a.sendDisplayList(ps)
		}
	}
}

func hasDisplay(ds []DisplayInfo, id uint32) bool {
	return slices.ContainsFunc(ds, func(d DisplayInfo) bool { return d.ID == id })
}

// Never use encoder configuration or another subscriber's first frame as proof
// that this peer has switched. Each capture generation owns its own latch.
func (w *displayWatch) routeCaptures(ds []DisplayInfo, target, retiring uint32, rollback bool) bool {
	peers := w.agent.displayPeers()
	if len(peers) == 1 {
		return w.routePeer(peers[0], ds, target, retiring, rollback)
	}
	// Stopping an old capture can take two seconds. Overlap independent peers
	// so the timeout is bounded by the slowest peer, not the sum of all waits.
	var wg sync.WaitGroup
	var pending atomic.Bool
	for _, ps := range peers {
		wg.Add(1)
		go func(ps *peerSession) {
			defer wg.Done()
			if !w.routePeer(ps, ds, target, retiring, rollback) {
				pending.Store(true)
			}
		}(ps)
	}
	wg.Wait()
	return !pending.Load()
}

func (w *displayWatch) routePeer(ps *peerSession, ds []DisplayInfo, target, retiring uint32, rollback bool) bool {
	ps.switchLock.Lock()
	defer ps.switchLock.Unlock()
	ps.capLock.Lock()
	id, done, first := ps.activeDisplayID, ps.capDone, ps.firstFrame
	ps.capLock.Unlock()
	if ps.rootCtx.Err() != nil || done == nil {
		return true
	}
	confirmed := first != nil && first.Load()
	stopped := false
	select {
	case <-done:
		confirmed = false
		stopped = true
	default:
	}
	retained := w.agent.extension.users[ps]
	switch {
	case rollback:
		if !retained && ps.migratingFrom == target && !confirmed && hasDisplay(ds, target) {
			ps.migratingFrom = 0
			w.switchTo(ps, target)
		}
	case !retained && id != target && (id == 0 || id == retiring || !hasDisplay(ds, id)):
		ps.migratingFrom = retiring
		w.switchTo(ps, target)
		return false
	case !retained && retiring != 0 && ps.migratingFrom == retiring:
		return confirmed
	case stopped && hasDisplay(ds, id) && time.Now().After(ps.nextDisplayRecovery):
		// A rapid unplug/replug can reuse the same display ID after capture exits.
		ps.nextDisplayRecovery = time.Now().Add(10 * time.Second)
		w.switchTo(ps, id)
	}
	return true
}

func (a *Agent) displayPeers() []*peerSession {
	a.peersMu.Lock()
	var peers []*peerSession
	for _, slot := range a.peers {
		if slot != nil && slot.peer != nil && !slot.peer.headless && !slot.peer.assistance() {
			peers = append(peers, slot.peer)
		}
	}
	a.peersMu.Unlock()
	return peers
}
