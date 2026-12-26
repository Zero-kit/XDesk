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
		{"windows", false, false, true, 4}, {"linux", false, false, false, 4}, {"windows", true, false, false, 2}, {"android", true, true, false, 2},
	} {
		s := &Session{remoteOS: tc.os}
		s.viewOnly.Store(tc.view)
		s.fixedShare.Store(tc.share)
		hint := linuxControlsHint(s)
		if strings.Contains(hint, "Shift+M") != tc.manage || !strings.Contains(hint, "Ctrl+Alt+O") || strings.Contains(hint, "Ctrl+Alt+V") == tc.share {
			t.Errorf("%v: wrong hint %q", tc, hint)
		}
		linuxSessionMenu(s, func(_ *Session, _, _ string, options []string) int {
			if len(options) != tc.count {
				t.Errorf("%v: wrong controls %v", tc, options)
			}
			return -1
		})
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
