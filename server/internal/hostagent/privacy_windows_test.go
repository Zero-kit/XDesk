package hostagent

import (
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsPrivacyShortcutUsesPhysicalModifierEvents(t *testing.T) {
	var keys privacyShortcutKeys
	keys.press(0xa1, false) // right Shift
	keys.press(0xa2, false) // left Ctrl
	keys.press(0xa4, false) // left Alt
	if !keys.press(0x50, false) || keys.press(0x50, true) {
		t.Fatal("expected the shortcut only on P down with all modifiers")
	}
	keys.press(0xa4, true)
	if keys.press(0x50, false) {
		t.Fatal("released Alt should prevent the shortcut")
	}
}

func TestWindowsPrivacyMessagePumpStopsWithoutWindow(t *testing.T) {
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		close(started)
		pumpWindowsPrivacyMessages(stop, 0, func() {})
		close(done)
	}()
	<-started
	select {
	case <-done:
		_ = windows.CloseHandle(stop)
		t.Fatal("message pump exited without a stop signal")
	case <-time.After(50 * time.Millisecond):
	}
	if err := windows.SetEvent(stop); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		_ = windows.CloseHandle(stop)
	case <-time.After(2 * time.Second):
		t.Fatal("stop signal did not wake message pump")
	}
}
