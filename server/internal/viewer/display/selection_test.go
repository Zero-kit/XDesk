package display

import (
	"testing"
	"time"
)

func TestDisplayPrediction(t *testing.T) {
	tabs := []Tab{{ID: 1, Active: true}, {ID: 2}, {ID: 3}}
	var view View
	d := NewSelection(func(next View) { view = next })
	d.Confirm(tabs)
	send := func(uint32) bool { return true }
	if d.Select(1, send) || d.Select(7, send) || !d.Select(3, send) {
		t.Fatal("invalid target accepted or valid target rejected")
	}
	if view.Tabs[0].Active || !view.Tabs[2].Active || !tabs[0].Active || !d.Confirmed()[0].Active {
		t.Fatal("selection should only affect the toolbar")
	}
	d.Confirm([]Tab{{ID: 1}, {ID: 2, Active: true}, {ID: 3}})
	if !view.Tabs[2].Active {
		t.Fatal("late intermediate reply replaced pending selection")
	}
	d.Confirm([]Tab{{ID: 1}, {ID: 2, Active: true}})
	if !view.Tabs[1].Active {
		t.Fatal("removed target remained selected")
	}
	d.Confirm(tabs)
	d.Select(3, send)
	d.Confirm([]Tab{{ID: 2}, {ID: 3, Active: true}})
	d.Confirm([]Tab{{ID: 2, Active: true}, {ID: 3}})
	if !view.Tabs[0].Active {
		t.Fatal("host confirmation did not clear the pending switch")
	}
}

func TestSelectionHidingAndCycling(t *testing.T) {
	var view View
	d := NewSelection(func(next View) { view = next })
	tabs := []Tab{{ID: 1}, {ID: 2, Active: true}, {ID: 3, Main: true}}
	d.Confirm(tabs)
	requests := make(chan uint32, 4)
	send := func(id uint32) bool { requests <- id; return true }
	expect := func(want uint32) {
		t.Helper()
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("requested %d, want %d", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing switch to %d", want)
		}
	}
	if !d.Hide(2, true, send) || !view.Hidden(2) || len(view.Visible()) != 2 {
		t.Fatal("detach failed")
	}
	expect(3)
	previous := view
	if !d.Hide(1, false, send) || d.Hide(3, false, send) || d.Cycle(send) {
		t.Fatal("last visible desktop must stay open")
	}
	d.Reattach(2)
	if !view.Hidden(1) || view.Hidden(2) || !previous.Hidden(2) || previous.Hidden(1) {
		t.Fatal("detached and stopped tabs or render snapshots were mixed")
	}
	if !d.Cycle(send) {
		t.Fatal("failed to cycle past the stopped tab")
	}
	expect(2)
	d.Restore(1, send)
	expect(1)
	if view.Hidden(1) || !view.Tabs[0].Active {
		t.Fatal("restore did not reselect the tab")
	}
	d.Confirm(nil)
}

func TestSelectionRejectsStaleRollback(t *testing.T) {
	views := make(chan View, 6)
	d := NewSelection(func(next View) { views <- next })
	d.Confirm([]Tab{{ID: 1, Active: true}, {ID: 2}, {ID: 3}})
	<-views
	send := func(uint32) bool { return true }
	d.Select(2, send)
	d.mu.Lock()
	first := d.pending
	d.mu.Unlock()
	d.Select(3, send)
	d.Select(2, send)
	d.rollback(first)
	d.mu.Lock()
	current := d.pending
	d.mu.Unlock()
	if current == nil || current.id != 2 || len(views) != 3 {
		t.Fatal("old timeout rolled back a newer switch to the same ID")
	}
	d.Select(3, func(uint32) bool { return false })
	if len(views) < 4 {
		t.Fatal("missing predicted render")
	}
	for range 4 {
		<-views
	}
	select {
	case view := <-views:
		if !view.Tabs[0].Active {
			t.Fatalf("failed send did not restore host selection: %+v", view)
		}
	case <-time.After(time.Second):
		t.Fatal("missing rollback after send failure")
	}
}
