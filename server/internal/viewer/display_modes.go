package viewer

import (
	"slices"

	"xdesk/server/internal/displayprotocol"
)

// The presets are requests until Windows can report an existing virtual
// output's modes. Once known, only surface supported presets in the quick list.
func extensionModeChoices(tabs []DisplayTab) (presets, supported []DisplayMode) {
	for _, tab := range tabs {
		if !tab.Managed || len(tab.Modes) == 0 {
			continue
		}
		if supported == nil || tab.Active {
			supported = tab.Modes
		}
		if tab.Active {
			break
		}
	}
	for _, preset := range displayprotocol.Presets {
		if len(supported) == 0 || slices.Contains(supported, preset) {
			presets = append(presets, preset)
		}
	}
	return presets, supported
}

func canAddManagedDisplay(tabs []DisplayTab) bool {
	managed := 0
	for _, tab := range tabs {
		if tab.Managed {
			managed++
		}
	}
	return len(tabs) > 0 && managed < 4
}

func canRemoveManagedDisplay(tabs []DisplayTab, id uint32) bool {
	return len(tabs) > 1 && slices.ContainsFunc(tabs, func(tab DisplayTab) bool {
		return tab.ID == id && tab.Managed && tab.Virtual && tab.Removable
	})
}
