// Package displayprotocol defines the wire format for host display inventories.
package displayprotocol

type Mode struct {
	Width       int `json:"width"`
	Height      int `json:"height"`
	RefreshRate int `json:"refresh_rate"`
}

type Display struct {
	ID          uint32 `json:"id"`
	Name        string `json:"name"`
	NameEN      string `json:"name_en,omitempty"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	RefreshRate int    `json:"refresh_rate"`
	IsMain      bool   `json:"is_main"`
	IsVirtual   bool   `json:"is_virtual"`
	Managed     bool   `json:"managed,omitempty"`
	Removable   bool   `json:"removable,omitempty"`
	Modes       []Mode `json:"modes,omitempty"`
}

type Snapshot struct {
	Type     string    `json:"type"`
	Displays []Display `json:"displays"`
	ActiveID uint32    `json:"active_id"`
}
