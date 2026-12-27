//go:build linux && !android && cgo

package viewer

import (
	"strings"
	"testing"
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
