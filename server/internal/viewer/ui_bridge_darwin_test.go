//go:build darwin && cgo

package viewer

import "testing"

func TestMacViewerBridgeWithoutSession(t *testing.T) {
	renderNativeDisplays([]DisplayTab{{ID: 1}})
	xdeskViewerSetClipboardMode(1)
	if xdeskViewerRemoteShortcuts() != nil {
		t.Fatal("shortcut callback returned actions without a session")
	}
}
