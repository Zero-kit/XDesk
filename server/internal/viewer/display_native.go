//go:build windows || ((darwin || linux) && !android && cgo)

package viewer

import "xdesk/server/internal/viewer/display"

var nativeSelection = display.NewSelection(renderNativeDisplays)

func SetNativeDisplays(tabs []DisplayTab) { nativeSelection.Confirm(tabs) }

func selectNativeDisplay(s *Session, id uint32) {
	if s != nil {
		nativeSelection.Select(id, s.SelectDisplay)
	}
}

func cycleNativeDisplay(s *Session) bool {
	return s != nil && nativeSelection.Cycle(s.SelectDisplay)
}
