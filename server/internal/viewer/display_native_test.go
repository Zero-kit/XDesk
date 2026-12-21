//go:build windows || ((darwin || linux) && !android && cgo)

package viewer

import (
	"strings"
	"testing"
)

func TestDisplayPrediction(t *testing.T) {
	tabs := []DisplayTab{{ID: 1, Active: true}, {ID: 2}, {ID: 3}}
	target := uint32(3)
	d := displaySelection{confirmed: tabs, pending: &target}
	if d.visible()[0].Active || !d.visible()[2].Active || !tabs[0].Active {
		t.Fatal("selection should only affect the toolbar")
	}
	d.confirm([]DisplayTab{{ID: 1}, {ID: 2, Active: true}, {ID: 3}})
	if !d.visible()[2].Active {
		t.Fatal("late intermediate reply replaced pending selection")
	}
	d.confirm([]DisplayTab{{ID: 1}, {ID: 2, Active: true}})
	if d.pending != nil || !d.visible()[1].Active {
		t.Fatal("removed target remained selected")
	}
	d.pending = &target
	d.confirm([]DisplayTab{{ID: 2}, {ID: 3, Active: true}})
	if d.pending != nil || !d.visible()[1].Active {
		t.Fatal("host confirmation not applied")
	}
}

func TestDisplayMetadata(t *testing.T) {
	var tabs []DisplayTab
	s := NewSession(Config{}, Callbacks{OnDisplays: func(next []DisplayTab) { tabs = next }})
	s.handleControlText([]byte(`{"type":"displays.list","active_id":12,"displays":[{"id":12,"name":"Panel","width":2560,"height":1440,"refresh_rate":60,"is_main":true,"is_virtual":true}]}`))
	if len(tabs) != 1 || tabs[0].marker() != "★V" || !strings.Contains(tabs[0].tooltip(), "Panel · 2560×1440@60Hz") {
		t.Fatalf("display details: %+v", tabs)
	}
}
