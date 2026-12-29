//go:build darwin && cgo

package viewer

import (
	"testing"
	"xdesk/server/internal/viewer/display"
)

func TestMacViewerBridgeWithoutSession(t *testing.T) {
	renderNativeDisplays(display.View{Tabs: []DisplayTab{{ID: 1}}})
	xdeskViewerSetClipboardMode(1)
	if xdeskViewerRemoteShortcuts() != nil {
		t.Fatal("shortcut callback returned actions without a session")
	}
}
