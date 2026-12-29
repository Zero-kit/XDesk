package display

import (
	"slices"
	"testing"
)

func TestExtensionModeChoices(t *testing.T) {
	presets, supported := ExtensionChoices(nil)
	if len(presets) != 5 || len(supported) != 0 {
		t.Fatalf("first screen choices: %v / %v", presets, supported)
	}
	activeModes := []Mode{
		{Width: 1920, Height: 1080, RefreshRate: 120},
		{Width: 2560, Height: 1600, RefreshRate: 144},
		{Width: 3440, Height: 1440, RefreshRate: 165},
	}
	commonMode := Mode{Width: 1920, Height: 1080, RefreshRate: 60}
	presets, supported = ExtensionChoices([]Tab{
		{Modes: []Mode{commonMode}},
		{Managed: true, Modes: []Mode{commonMode}},
		{Managed: true, Active: true, Modes: activeModes},
	})
	if !slices.Equal(presets, activeModes[:1]) || !slices.Equal(supported, activeModes) {
		t.Fatalf("additional screen choices: %v / %v", presets, supported)
	}
}

func TestManagedDisplayActions(t *testing.T) {
	physical := Tab{ID: 1}
	virtual := Tab{ID: 2, Managed: true, Virtual: true, Removable: true}
	if CanAdd(nil) || !CanAdd([]Tab{physical}) {
		t.Fatal("the first display can be created only after the host reports its inventory")
	}
	if CanAdd([]Tab{physical, virtual, virtual, virtual, virtual}) {
		t.Fatal("the client must respect the four managed display limit")
	}
	if CanRemove([]Tab{virtual}, virtual.ID) {
		t.Fatal("the last display must not be removable")
	}
	if CanRemove([]Tab{physical, virtual}, physical.ID) ||
		!CanRemove([]Tab{physical, virtual}, virtual.ID) {
		t.Fatal("only the removable managed virtual display may be removed")
	}
	virtual.Removable = false
	if CanRemove([]Tab{physical, virtual}, virtual.ID) {
		t.Fatal("removal must follow the host's permission for this viewer")
	}
}

func TestGroupModesRetainsHostOrder(t *testing.T) {
	a := Mode{Width: 1920, Height: 1080, RefreshRate: 120}
	b := Mode{Width: 2560, Height: 1440, RefreshRate: 60}
	c := a
	c.RefreshRate = 60
	g := GroupModes([]Mode{a, b, c})
	if len(g) != 2 || g[0].Width != 1920 || g[0].Height != 1080 || !slices.Equal(g[0].Modes, []Mode{a, c}) || !slices.Equal(g[1].Modes, []Mode{b}) {
		t.Fatal(g)
	}
}
