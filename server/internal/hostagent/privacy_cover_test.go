package hostagent

import (
	"reflect"
	"testing"
)

func TestPrivacyCoverKeepsOldWindowsUntilTopologyIsCovered(t *testing.T) {
	old := privacyRect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	resized := privacyRect{Left: 0, Top: 0, Right: 2560, Bottom: 1440}
	added := privacyRect{Left: -1280, Top: 200, Right: 0, Bottom: 1224}
	overlays := map[privacyRect]uintptr{old: 1}
	var closed []uintptr
	destroy := func(hwnd uintptr) { closed = append(closed, hwnd) }
	place := func(previous uintptr, rect privacyRect) uintptr {
		if rect == resized && previous == 0 {
			return 2
		}
		if rect == added {
			return 0
		}
		return previous
	}
	if reconcilePrivacyCover(overlays, []privacyRect{resized, added}, place, destroy) ||
		overlays[old] != 1 || overlays[resized] != 2 || len(closed) != 0 {
		t.Fatal("partial topology update removed existing coverage")
	}
	if !reconcilePrivacyCover(overlays, []privacyRect{added, resized}, func(previous uintptr, rect privacyRect) uintptr {
		if rect == added {
			return 3
		}
		if previous != 2 {
			t.Fatal("existing resized window was not reused")
		}
		return previous
	}, destroy) || !reflect.DeepEqual(closed, []uintptr{1}) || len(overlays) != 2 {
		t.Fatal("old overlay was not retired after covering the new topology")
	}
	if bounds := privacyCoverBounds([]privacyRect{added, resized}); bounds != (privacyRect{-1280, 0, 2560, 1440}) {
		t.Fatalf("incorrect fallback bounds: %+v", bounds)
	}
}

func TestPrivacyCoverBoundsEmpty(t *testing.T) {
	if bounds := privacyCoverBounds(nil); bounds != (privacyRect{}) {
		t.Fatalf("empty bounds: %+v", bounds)
	}
}
