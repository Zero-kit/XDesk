//go:build windows || ((darwin || linux) && !android && cgo)

package viewer

import (
	"slices"
	"sync"
	"time"
)

// Only the toolbar is optimistic. Input and stream configuration follow the host.
type displaySelection struct {
	mu        sync.Mutex
	confirmed []DisplayTab
	pending   *uint32
}

var nativeSelection displaySelection

func (d *displaySelection) visible() []DisplayTab {
	if d.pending == nil {
		return d.confirmed
	}
	tabs := slices.Clone(d.confirmed)
	for i := range tabs {
		tabs[i].Active = tabs[i].ID == *d.pending
	}
	return tabs
}

func (d *displaySelection) confirm(tabs []DisplayTab) {
	d.confirmed = tabs
	if d.pending != nil && !slices.ContainsFunc(tabs, func(t DisplayTab) bool { return t.ID == *d.pending && !t.Active }) {
		d.pending = nil
	}
}

func SetNativeDisplays(tabs []DisplayTab) {
	d := &nativeSelection
	d.mu.Lock()
	defer d.mu.Unlock()
	d.confirm(tabs)
	renderNativeDisplays(d.visible())
}

func selectNativeDisplay(s *Session, id uint32) {
	d := &nativeSelection
	d.mu.Lock()
	if !slices.ContainsFunc(d.visible(), func(t DisplayTab) bool { return t.ID == id && !t.Active }) {
		d.mu.Unlock()
		return
	}
	d.pending = &id
	renderNativeDisplays(d.visible())
	d.mu.Unlock()
	rollback := func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.pending == &id {
			d.pending = nil
			renderNativeDisplays(d.confirmed)
		}
	}
	time.AfterFunc(1500*time.Millisecond, rollback)
	go func() {
		if !s.SelectDisplay(id) {
			rollback()
		}
	}()
}

func cycleNativeDisplay(s *Session) bool {
	d := &nativeSelection
	d.mu.Lock()
	tabs := d.visible()
	d.mu.Unlock()
	if s == nil || len(tabs) < 2 {
		return false
	}
	i := slices.IndexFunc(tabs, func(t DisplayTab) bool { return t.Active })
	selectNativeDisplay(s, tabs[(i+1)%len(tabs)].ID)
	return true
}
