//go:build linux && !android && cgo

package viewer

import (
	"strings"
	"testing"

	"xdesk/server/internal/viewer/clipboard"
	"xdesk/server/internal/viewer/display"
)

func TestLinuxSessionControls(t *testing.T) {
	for _, tc := range []struct {
		os                  string
		view, share, manage bool
		count               int
	}{
		{"windows", false, false, true, 6}, {"linux", false, false, false, 6}, {"darwin", false, false, false, 6},
		{"", false, false, false, 5}, {"windows", true, false, false, 3}, {"android", true, true, false, 3},
	} {
		s := &Session{remoteOS: tc.os}
		s.viewOnly.Store(tc.view)
		s.fixedShare.Store(tc.share)
		hint := linuxControlsHint(s)
		if strings.Contains(hint, "Shift+M") != tc.manage || !strings.Contains(hint, "Ctrl+Alt+O") || strings.Contains(hint, "Ctrl+Alt+V") == tc.share {
			t.Errorf("%v: wrong hint %q", tc, hint)
		}
		capture := linuxSessionMenu(s, func(_ *Session, _, _ string, options []string) int {
			if len(options) != tc.count {
				t.Errorf("%v: wrong controls %v", tc, options)
			}
			return len(options) - 1
		})
		if !capture {
			t.Errorf("%v: local screenshot unavailable", tc)
		}
	}
}

func TestLinuxSessionCmdCtrlSwap(t *testing.T) {
	s := NewSession(Config{DeviceOS: "darwin"}, Callbacks{})
	for _, want := range []bool{true, false} {
		call := 0
		capture := linuxSessionMenu(s, func(_ *Session, _, _ string, options []string) int {
			call++
			if call == 2 && !strings.Contains(options[2], "Cmd / Ctrl") {
				t.Fatalf("wrong input controls: %v", options)
			}
			return 2
		})
		if capture || call != 2 || s.cmdCtrlSwap.Load() != want {
			t.Fatalf("swap did not toggle to %v", want)
		}
	}
	linuxSessionMenu(s, func(_ *Session, _, _ string, options []string) int {
		if len(options) == 3 {
			s.SetViewOnly(true)
		}
		return 2
	})
	if s.cmdCtrlSwap.Load() {
		t.Fatal("stale input menu changed the swap setting after switching to view only")
	}
}

func TestLinuxClipboardMenuBoundsSavedMode(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	images := nativeClipboardImages
	defer func() { nativeClipboardImages = images }()
	nativeClipboardImages = false
	s.clipboard.Set(clipboard.Rich)
	names := s.nativeClipboardLabels()
	calls := 0
	linuxSessionMenu(s, func(_ *Session, _, info string, _ []string) int {
		calls++
		switch calls {
		case 1:
			return 2 // Input settings
		case 2:
			if !strings.HasSuffix(info, names[len(names)-1]) {
				t.Fatalf("invalid clipboard mode showed %q", info)
			}
			return 1 // Clipboard picker
		default:
			return -1
		}
	})
	if calls != 3 {
		t.Fatal("clipboard picker did not remain accessible")
	}
}

func TestLinuxDisplayManagementReportsUnavailableActions(t *testing.T) {
	previous := nativeSelection
	nativeSelection = display.NewSelection(nil)
	t.Cleanup(func() { nativeSelection = previous })
	var notice string
	s := NewSession(Config{}, Callbacks{OnNotice: func(msg string) { notice = msg }})
	manageLinuxDisplay(s, 0)
	if notice != Localized("正在等待显示器列表，请稍后再试", "Waiting for the display list. Try again shortly.") {
		t.Fatalf("missing empty inventory notice: %q", notice)
	}
	nativeSelection.Confirm([]DisplayTab{{ID: 1, Managed: true, Virtual: true}})
	manageLinuxDisplay(s, 1)
	if notice != Localized("此虚拟显示器没有可用的管理操作", "No management actions are available for this virtual display.") {
		t.Fatalf("missing notice for a display without management actions: %q", notice)
	}
}

func TestLinuxPowerRequiresConfirmation(t *testing.T) {
	s := &Session{}
	for _, action := range []int{1, 2, 3, 4} {
		calls := 0
		linuxSessionMenu(s, func(_ *Session, _, _ string, options []string) int {
			calls++
			switch calls {
			case 1:
				return 3
			case 2:
				return action
			case 3:
				if len(options) != 1 {
					t.Fatal("missing confirmation")
				}
			}
			return -1
		})
		if calls != 3 {
			t.Errorf("power action %d skipped confirmation", action)
		}
	}
}

func TestLinuxShortcutMenuFollowsWindowsCapability(t *testing.T) {
	s := NewSession(Config{DeviceOS: "windows"}, Callbacks{})
	for _, cad := range []bool{false, true} {
		s.canSendCAD.Store(!cad)
		calls := 0
		linuxSessionMenu(s, func(_ *Session, _, _ string, options []string) int {
			calls++
			if calls == 1 {
				s.canSendCAD.Store(cad) // The host updates while the session picker is open.
				return 4
			}
			if (options[0] == "Ctrl+Alt+Del") != cad || options[len(options)-1] != "PrintScreen" {
				t.Fatalf("wrong shortcuts for can_send_cad=%v: %v", cad, options)
			}
			return -1
		})
		if calls != 2 {
			t.Fatal("shortcut picker missing")
		}
	}
}
