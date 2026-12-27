//go:build windows

package viewer

import "testing"

func TestWinMenuReentrantOpenDismissesActivePopup(t *testing.T) {
	const owner = 1
	winMenuState.parent = owner
	winMenuState.hwnd = 2
	winMenuState.items = []winMenuItem{{Label: "existing"}}
	winMenuState.done = false
	t.Cleanup(func() { winMenuState = winShadcnMenuState{} })

	if pickWinMenu(owner, winRect{}, []winMenuItem{{Label: "second"}}) != 0 {
		t.Fatal("reentrant click returned a selection")
	}
	if !winMenuState.done || winMenuState.hwnd != 2 || winMenuState.items[0].Label != "existing" {
		t.Fatal("reentrant click did not leave the existing popup in control of cleanup")
	}
}

func TestWinMenuNavigationAndViewOnly(t *testing.T) {
	items := []winMenuItem{{Cmd: cmdViewOnly}, {Header: true}, {Cmd: cmdToolFiles}, {Separator: true}, {Cmd: cmdPowerRestart}, {Cmd: cmdSyncClip}, {Cmd: cmdNextDisplay}}
	m := winShadcnMenuState{items: items, hoverIdx: -1, viewport: 60, maxOffset: 80}
	for i := range items {
		y := int32(i * 20)
		m.rects = append(m.rects, winRect{Top: y, Bottom: y + 20})
	}
	m.key(0x28)
	m.key(0x28)
	if m.hoverIdx != 2 {
		t.Fatal("Header became actionable")
	}
	m.key(0x28)
	if m.hoverIdx != 4 || m.offset != 40 {
		t.Fatal("Navigation failed to reveal hidden row")
	}
	m.key(0x0d)
	if m.selected != cmdPowerRestart || !m.done {
		t.Fatal("Enter ignored")
	}
	got := availableWinActions(items, winActionAccess{viewOnly: true, clipboard: true})
	if len(got) != 2 || got[0].Cmd != cmdViewOnly || got[1].Cmd != cmdNextDisplay {
		t.Fatalf("view-only actions: %+v", got)
	}
}

func TestWinMenuClipboardModeRemainsAvailableWhenSyncIsOff(t *testing.T) {
	items := []winMenuItem{{Cmd: cmdClipboardMode}, {Cmd: cmdSyncClip}, {Cmd: cmdShortcutBase}}
	for _, restricted := range []winActionAccess{{viewOnly: true}, {fixedShare: true}} {
		if len(availableWinActions(items, restricted)) != 0 {
			t.Fatal("input exposed to a view-only session")
		}
	}
	got := availableWinActions(items, winActionAccess{})
	if len(got) != 2 || got[0].Cmd != cmdClipboardMode || got[1].Cmd != cmdShortcutBase {
		t.Fatalf("unexpected actions with clipboard off: %+v", got)
	}
}
