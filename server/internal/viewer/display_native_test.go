package viewer

import (
	"strings"
	"testing"
)

func TestDisplayMetadata(t *testing.T) {
	var tabs []DisplayTab
	s := NewSession(Config{}, Callbacks{OnDisplays: func(next []DisplayTab) { tabs = next }})
	s.handleControlText([]byte(`{"type":"displays.list","active_id":12,"displays":[{"id":12,"name":"Panel","width":2560,"height":1440,"refresh_rate":60,"is_main":true,"is_virtual":true}]}`))
	if len(tabs) != 1 || tabs[0].Marker() != "★V" || !strings.Contains(tabs[0].Tooltip(displayLabels()), "Panel · 2560×1440@60Hz") {
		t.Fatalf("display details: %+v", tabs)
	}
}
