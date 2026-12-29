package display

import (
	"reflect"
	"testing"

	"xdesk/server/internal/displayprotocol"
)

func TestHiddenDisplayStateIsPrunedAfterRemoval(t *testing.T) {
	stopped := map[uint32]bool{2: true, 3: true}
	detached := map[uint32]bool{3: true, 4: true}
	pruneHiddenDisplays([]Tab{{ID: 1}, {ID: 2}, {ID: 4}}, stopped, detached)
	if !reflect.DeepEqual(stopped, map[uint32]bool{2: true}) || !reflect.DeepEqual(detached, map[uint32]bool{4: true}) {
		t.Fatalf("stopped=%v detached=%v", stopped, detached)
	}
}

func TestHostInventoryUsesConfirmedActiveAndLocale(t *testing.T) {
	host := []displayprotocol.Display{{ID: 2, Name: "Built in", IsMain: true}, {ID: 3, Name: "Panel", NameEN: "External", IsMain: true, Managed: true, RefreshRate: 120}}
	got := FromHost(host, 3, true)
	if !got.Known || got.Primary || got.NextID != 2 || got.Name != "External" || got.RefreshRate != 120 || !got.Tabs[1].Active {
		t.Fatal(got)
	}
	got = FromHost(host, 2, false)
	if !got.Primary || got.NextID != 3 || got.Tabs[1].Name != "Panel" {
		t.Fatal(got)
	}
	got = FromHost(host, 77, false)
	if got.Known || got.NextID != 0 || got.Name != "" || got.Primary {
		t.Fatal(got)
	}
}
