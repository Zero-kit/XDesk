package display

import (
	"maps"
	"slices"
	"sync"
	"time"
)

// View is the immutable inventory rendered by one native window. Only the
// toolbar predicts a pending switch. Session input uses the confirmed host ID.
type View struct {
	Tabs   []Tab
	hidden map[uint32]bool
}

func (v View) Hidden(id uint32) bool { return v.hidden[id] }

// Visible keeps the active desktop accessible if a switch fails.
func (v View) Visible() []Tab {
	return slices.DeleteFunc(slices.Clone(v.Tabs), func(tab Tab) bool { return !tab.Active && v.Hidden(tab.ID) })
}

type prediction struct {
	id    uint32
	timer *time.Timer
}

type Selection struct {
	mu                sync.Mutex
	confirmed         []Tab
	stopped, detached map[uint32]bool
	pending           *prediction
	render            func(View)
}

// Render is serialized with changes and must not re-enter Selection.
func NewSelection(render func(View)) *Selection {
	return &Selection{render: render, stopped: make(map[uint32]bool), detached: make(map[uint32]bool)}
}

func (d *Selection) view() View {
	tabs := slices.Clone(d.confirmed)
	if d.pending != nil {
		for i := range tabs {
			tabs[i].Active = tabs[i].ID == d.pending.id
		}
	}
	hidden := maps.Clone(d.stopped)
	maps.Copy(hidden, d.detached)
	return View{Tabs: tabs, hidden: hidden}
}

func (d *Selection) publish() {
	if d.render != nil {
		d.render(d.view())
	}
}

func (d *Selection) Refresh() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.publish()
}

func (d *Selection) Confirmed() []Tab {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.confirmed)
}

func (d *Selection) Confirm(tabs []Tab) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.confirmed = slices.Clone(tabs)
	pruneHiddenDisplays(tabs, d.stopped, d.detached)
	if d.pending != nil && !slices.ContainsFunc(tabs, func(tab Tab) bool { return tab.ID == d.pending.id && !tab.Active }) {
		d.pending.timer.Stop()
		d.pending = nil
	}
	d.publish()
}

func (d *Selection) rollback(p *prediction) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending == p {
		p.timer.Stop()
		d.pending = nil
		d.publish()
	}
}

func (d *Selection) predict(id uint32, send func(uint32) bool) {
	if d.pending != nil {
		d.pending.timer.Stop()
	}
	p := &prediction{id: id}
	d.pending = p
	p.timer = time.AfterFunc(1500*time.Millisecond, func() { d.rollback(p) })
	d.publish()
	go func() {
		if !send(id) {
			d.rollback(p)
		}
	}()
}

func (d *Selection) Select(id uint32, send func(uint32) bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !slices.ContainsFunc(d.view().Visible(), func(t Tab) bool { return t.ID == id && !t.Active }) {
		return false
	}
	d.predict(id, send)
	return true
}

func (d *Selection) Cycle(send func(uint32) bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	tabs := d.view().Visible()
	if len(tabs) < 2 {
		return false
	}
	i := slices.IndexFunc(tabs, func(t Tab) bool { return t.Active })
	d.predict(tabs[(i+1)%len(tabs)].ID, send)
	return true
}

// Hide affects this window alone. Prefer the main display when the selected
// tab is hidden and never leave the window without a visible desktop.
func (d *Selection) Hide(id uint32, detached bool, send func(uint32) bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	var found, active bool
	var fallback *Tab
	for _, tab := range d.view().Visible() {
		if tab.ID == id {
			found, active = true, tab.Active
		} else if fallback == nil || tab.Main {
			fallback = &tab
		}
	}
	if !found || fallback == nil {
		return false
	}
	if detached {
		d.detached[id] = true
	} else {
		d.stopped[id] = true
	}
	if active {
		d.predict(fallback.ID, send)
	} else {
		d.publish()
	}
	return true
}

func (d *Selection) Restore(id uint32, send func(uint32) bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.stopped, id)
	delete(d.detached, id)
	if slices.ContainsFunc(d.view().Tabs, func(t Tab) bool { return t.ID == id && !t.Active }) {
		d.predict(id, send)
	} else {
		d.publish()
	}
}

// A detached window can close after a user has explicitly stopped viewing it.
func (d *Selection) Reattach(id uint32) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.detached, id)
	d.publish()
}
