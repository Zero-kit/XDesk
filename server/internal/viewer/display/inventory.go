// Package display owns host display inventory, mode choices and local tab state.
package display

import (
	"fmt"
	"slices"
	"strings"

	"xdesk/server/internal/displayprotocol"
)

type Mode = displayprotocol.Mode

type Tab struct {
	Modes       []Mode `json:"modes"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	RefreshRate int    `json:"refresh_rate"`
	Main        bool   `json:"is_main"`
	Virtual     bool   `json:"is_virtual"`
	Managed     bool   `json:"managed"`
	Removable   bool   `json:"removable"`
	NameEN      string `json:"name_en,omitempty"`
	ID          uint32 `json:"id"`
	Name        string `json:"name"`
	Active      bool   `json:"active"`
}

type Inventory struct {
	Tabs           []Tab
	Name           string
	RefreshRate    int
	NextID         uint32
	Known, Primary bool
}

func FromHost(host []displayprotocol.Display, activeID uint32, english bool) Inventory {
	inv := Inventory{Tabs: make([]Tab, 0, len(host))}
	for i, d := range host {
		label := d.Name
		if english && d.NameEN != "" {
			label = d.NameEN
		}
		inv.Tabs = append(inv.Tabs, Tab{
			ID: d.ID, Name: label, NameEN: d.NameEN, Width: d.Width, Height: d.Height,
			RefreshRate: d.RefreshRate, Main: d.IsMain, Virtual: d.IsVirtual, Managed: d.Managed,
			Removable: d.Removable, Modes: d.Modes, Active: d.ID == activeID,
		})
		if d.ID == activeID {
			inv.Known = true
			inv.Primary = d.IsMain && !d.Managed
			inv.Name, inv.RefreshRate = label, d.RefreshRate
			if len(host) > 1 {
				inv.NextID = host[(i+1)%len(host)].ID
			}
		}
	}
	return inv
}

type Labels struct{ Primary, Virtual, Open, Close string }

func (d Tab) Marker() string {
	var marker string
	if d.Main {
		marker = "★"
	}
	if d.Virtual {
		marker += "V"
	}
	return marker
}

func (d Tab) Tooltip(labels Labels) string {
	parts := []string{d.Name}
	var spec string
	if d.Width > 0 && d.Height > 0 {
		spec = fmt.Sprintf("%d×%d", d.Width, d.Height)
	}
	if d.RefreshRate > 0 {
		if spec != "" {
			spec += "@"
		}
		spec += fmt.Sprintf("%dHz", d.RefreshRate)
	}
	if spec != "" {
		parts = append(parts, spec)
	}
	var badges []string
	if d.Main {
		badges = append(badges, labels.Primary)
	}
	if d.Virtual {
		badges = append(badges, labels.Virtual)
	}
	text := strings.Join(parts, " · ")
	if len(badges) > 0 {
		text += labels.Open + strings.Join(badges, " / ") + labels.Close
	}
	return text
}

// Managed displays can reuse a slot after removal. Forget any local
// hiding state for outputs that left the host inventory.
func pruneHiddenDisplays(displays []Tab, hidden ...map[uint32]bool) {
	if len(displays) == 0 {
		return
	}
	for _, group := range hidden {
		for id := range group {
			if !slices.ContainsFunc(displays, func(t Tab) bool { return t.ID == id }) {
				delete(group, id)
			}
		}
	}
}
