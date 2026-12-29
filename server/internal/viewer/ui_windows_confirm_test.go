//go:build windows

package viewer

import "testing"

func TestWindowsConfirmRejectsReentryBeforeCreatingWindow(t *testing.T) {
	if !winConfirmState.active.CompareAndSwap(false, true) {
		t.Fatal("confirmation already active")
	}
	defer winConfirmState.active.Store(false)
	winConfirmState.mu.Lock()
	firstTitle := winConfirmState.title
	winConfirmState.title = "first"
	winConfirmState.mu.Unlock()
	defer func() {
		winConfirmState.mu.Lock()
		winConfirmState.title = firstTitle
		winConfirmState.mu.Unlock()
	}()
	if showShadcnWinConfirm(0, "second", "", "") {
		t.Fatal("reentrant confirmation approved a second action")
	}
	winConfirmState.mu.Lock()
	title := winConfirmState.title
	winConfirmState.mu.Unlock()
	if title != "first" {
		t.Fatal("reentrant confirmation overwrote the first action")
	}
	if !winConfirmState.active.Load() {
		t.Fatal("reentrant confirmation cleared the active guard")
	}
}
