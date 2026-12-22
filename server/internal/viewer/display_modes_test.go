package viewer

import (
	"slices"
	"testing"
)

func TestExtensionModeChoices(t *testing.T) {
	presets, supported := extensionModeChoices(nil)
	if len(presets) != 5 || len(supported) != 0 {
		t.Fatalf("first screen choices: %v / %v", presets, supported)
	}
	activeModes := []DisplayMode{
		{Width: 1920, Height: 1080, RefreshRate: 120},
		{Width: 2560, Height: 1600, RefreshRate: 144},
		{Width: 3440, Height: 1440, RefreshRate: 165},
	}
	commonMode := DisplayMode{Width: 1920, Height: 1080, RefreshRate: 60}
	presets, supported = extensionModeChoices([]DisplayTab{
		{Modes: []DisplayMode{commonMode}},
		{Managed: true, Modes: []DisplayMode{commonMode}},
		{Managed: true, Active: true, Modes: activeModes},
	})
	if !slices.Equal(presets, activeModes[:1]) || !slices.Equal(supported, activeModes) {
		t.Fatalf("additional screen choices: %v / %v", presets, supported)
	}
}

func TestManagedDisplayActions(t *testing.T) {
	physical := DisplayTab{ID: 1}
	virtual := DisplayTab{ID: 2, Managed: true, Virtual: true, Removable: true}
	if canAddManagedDisplay(nil) || !canAddManagedDisplay([]DisplayTab{physical}) {
		t.Fatal("the first display can be created only after the host reports its inventory")
	}
	if canAddManagedDisplay([]DisplayTab{physical, virtual, virtual, virtual, virtual}) {
		t.Fatal("the client must respect the four managed display limit")
	}
	if canRemoveManagedDisplay([]DisplayTab{virtual}, virtual.ID) {
		t.Fatal("the last display must not be removable")
	}
	if canRemoveManagedDisplay([]DisplayTab{physical, virtual}, physical.ID) ||
		!canRemoveManagedDisplay([]DisplayTab{physical, virtual}, virtual.ID) {
		t.Fatal("only the removable managed virtual display may be removed")
	}
	virtual.Removable = false
	if canRemoveManagedDisplay([]DisplayTab{physical, virtual}, virtual.ID) {
		t.Fatal("removal must follow the host's permission for this viewer")
	}
}
