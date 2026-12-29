package viewer

import (
	"os"
	"runtime"
	"testing"
	"unsafe"

	"xdesk/server/internal/viewer/desktop"
)

// This test creates real Win32 windows. Run it in an interactive desktop session.
func TestWinStreamHintPointerInteraction(t *testing.T) {
	if os.Getenv("XDESK_TEST_WINDOWS_POPUPS") != "1" {
		t.Skip("set XDESK_TEST_WINDOWS_POPUPS=1 in an interactive Windows session")
	}

	owner := newWinPopupTestWindow(t)

	showWinStreamHint(owner)
	hint := winStreamHintWindow
	if hint == 0 {
		t.Fatal("stream hint did not open")
	}
	defer func() {
		if winStreamHintWindow == hint {
			procDestroyWindow.Call(hint)
		}
	}()

	var client winRect
	if result, _, err := procGetClientRect.Call(hint, uintptr(unsafe.Pointer(&client))); result == 0 {
		t.Fatalf("read stream hint bounds: %v", err)
	}
	button := winStreamHintButtonBounds(client, winDPI(hint))
	if button.Left <= 0 || button.Right > client.Right || button.Bottom > client.Bottom ||
		button.Right <= button.Left || button.Bottom <= button.Top {
		t.Fatalf("dismiss button %v is outside stream hint %v", button, client)
	}
	mouseCoordinates := func(x, y int32) uintptr {
		return uintptr(uint32(uint16(x)) | uint32(uint16(y))<<16)
	}
	buttonCenter := mouseCoordinates((button.Left+button.Right)/2, (button.Top+button.Bottom)/2)
	aboveButton := mouseCoordinates((button.Left+button.Right)/2, button.Top-1)

	procSendMessageW.Call(hint, wmMouseMove, 0, buttonCenter)
	if !winStreamHintHover {
		t.Fatal("moving over the dismiss button did not activate hover")
	}
	procUpdateWindow.Call(hint)
	procSendMessageW.Call(hint, wmMouseLeave, 0, 0)
	if winStreamHintHover {
		t.Fatal("leaving the hint did not clear hover")
	}
	procSendMessageW.Call(hint, wmLButtonUp, 0, aboveButton)
	if winStreamHintWindow != hint {
		t.Fatal("a click just outside the dismiss button closed the hint")
	}
	procSendMessageW.Call(hint, wmLButtonUp, 0, buttonCenter)
	if winStreamHintWindow != 0 || winStreamHintHover {
		t.Fatal("clicking the dismiss button did not clear the hint")
	}
}

// The visual check uses the production popup code without connecting to a remote desktop.
func TestWinPopupVisualInspection(t *testing.T) {
	if os.Getenv("XDESK_TEST_WINDOWS_VISUAL") != "1" {
		t.Skip("set XDESK_TEST_WINDOWS_VISUAL=1 on a Windows 11 desktop")
	}

	owner := newWinPopupTestWindow(t)
	originalTheme := winViewerTheme.Load()
	defer winViewerTheme.Store(originalTheme)
	for _, step := range []struct {
		theme desktop.Theme
		name  string
	}{
		{desktop.ThemeLight, "Light"},
		{desktop.ThemeDark, "Dark"},
	} {
		winViewerTheme.Store(int32(step.theme))
		title := step.name + " theme"
		pickWinMenu(owner, winRect{Left: 45, Top: 25, Right: 100, Bottom: 50}, []winMenuItem{
			{Label: title + " · Escape closes this menu", Header: true},
			{Label: "Normal item", Cmd: 1},
			{Separator: true},
			{Label: "Danger item", Danger: true, Cmd: 2},
		})
		showShadcnWinConfirm(owner, title+" · confirmation",
			"Inspect the window edge and buttons. Press Escape or click Cancel to continue.", "Confirm")
		showWinStreamHint(owner)
		if winStreamHintWindow == 0 {
			t.Fatalf("%s stream hint did not open", step.name)
		}
		for winStreamHintWindow != 0 {
			var message winMsg
			result, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
			if int32(result) <= 0 {
				procDestroyWindow.Call(winStreamHintWindow)
				t.Fatalf("%s stream hint ended before the window closed", step.name)
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&message)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&message)))
		}
	}
}

func newWinPopupTestWindow(t *testing.T) uintptr {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)

	instance, _, _ := procGetModuleHandleW.Call(0)
	class := utf16Ptr("STATIC")
	title := utf16Ptr("XDesk Windows popup check")
	owner, _, err := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow|wsVisible, 30, 30, 640, 420,
		0, 0, instance, 0,
	)
	runtime.KeepAlive(class)
	runtime.KeepAlive(title)
	if owner == 0 {
		t.Fatalf("create owner window: %v", err)
	}
	t.Cleanup(func() { procDestroyWindow.Call(owner) })

	winUI.mu.Lock()
	previousVideoWindow := winUI.videoHwnd
	winUI.videoHwnd = owner
	winUI.mu.Unlock()
	t.Cleanup(func() {
		winUI.mu.Lock()
		winUI.videoHwnd = previousVideoWindow
		winUI.mu.Unlock()
	})
	return owner
}
