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
