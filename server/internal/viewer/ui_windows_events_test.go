//go:build windows

package viewer

import "xdesk/server/internal/viewer/desktop"

import "testing"

func TestWinLocalShortcuts(t *testing.T) {
	for _, tc := range []struct {
		key              uint16
		ctrl, alt, shift bool
		command          uintptr
	}{
		{'D', true, true, false, cmdNextDisplay},
		{'F', true, true, false, cmdFullscreen},
		{'K', true, true, false, cmdCaptureSysKeys},
		{'L', true, true, false, cmdToggleLock},
		{'L', true, true, true, cmdAutoMouse},
		{'V', true, true, false, cmdViewOnly},
		{'I', true, false, true, cmdMetricsHUD},
		{0x7a, false, false, false, cmdFullscreen},
		{'V', true, false, false, 0},
		{'L', false, true, false, 0},
	} {
		if got := winViewerShortcut(tc.key, tc.ctrl, tc.alt, tc.shift); got != tc.command {
			t.Errorf("shortcut %+v produced command %d", tc, got)
		}
	}
}

func TestWinFullscreenHUDUsesDarkPalette(t *testing.T) {
	prev := winViewerTheme.Swap(int32(desktop.ThemeLight))
	defer winViewerTheme.Store(prev)
	previousUI := winUI
	defer func() { winUI = previousUI }()
	winUI = &winUIState{}
	if curWinPalette().Dark {
		t.Fatal("windowed toolbar lost the light theme")
	}
	winUI.fullscreen = true
	if got := curWinPalette(); !got.Dark || got.BarBg != rgbColor(24, 24, 27) || got.ActiveBg != rgbColor(250, 250, 250) {
		t.Fatalf("unexpected full-screen palette %+v", got)
	}
}

func TestWinFullscreenBarDoesNotActivateOrRelayMouse(t *testing.T) {
	// These messages must be consumed without consulting a window, a
	// streaming session, or any live input device.
	if got := winFullscreenBarProc(0, 0x0021, 0, 0); got != 3 {
		t.Fatalf("WM_MOUSEACTIVATE returned %d, want MA_NOACTIVATE", got)
	}
	for _, msg := range []uint32{wmMouseWheel, wmMouseHWheel, wmRButtonDown, wmMButtonDown, wmMButtonUp, wmXButtonDown, wmXButtonUp} {
		if got := winFullscreenBarProc(0, msg, 0, 0); got != 1 {
			t.Errorf("message %#x was not consumed", msg)
		}
	}
}
