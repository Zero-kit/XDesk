package display

import (
	"slices"

	"xdesk/server/internal/displayprotocol"
)

// The presets are requests until Windows can report an existing virtual
// output's modes. Once known, only surface supported presets in the quick list.
func ExtensionChoices(tabs []Tab) (presets, supported []Mode) {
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

func CanAdd(tabs []Tab) bool {
	managed := 0
	for _, tab := range tabs {
		if tab.Managed {
			managed++
		}
	}
	return len(tabs) > 0 && managed < 4
}

func (t Tab) CanRemove(total int) bool {
	return total > 1 && t.Managed && t.Virtual && t.Removable
}

func CanRemove(tabs []Tab, id uint32) bool {
	return slices.ContainsFunc(tabs, func(tab Tab) bool {
		return tab.ID == id && tab.CanRemove(len(tabs))
	})
}

type Resolution struct {
	Width, Height int
	Modes         []Mode
}

// GroupModes preserves the host's preferred resolution and refresh ordering.
func GroupModes(modes []Mode) []Resolution {
	var groups []Resolution
	index := make(map[[2]int]int)
	for _, mode := range modes {
		key := [2]int{mode.Width, mode.Height}
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, Resolution{Width: mode.Width, Height: mode.Height})
		}
		groups[i].Modes = append(groups[i].Modes, mode)
	}
	return groups
}
