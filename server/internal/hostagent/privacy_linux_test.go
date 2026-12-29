package hostagent

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestX11BlackoutRetriesOnlyFailedOutputs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("PRIVACY_TEST_LOG", filepath.Join(dir, "calls"))
	t.Setenv("PRIVACY_TEST_RETRY", filepath.Join(dir, "retry"))
	stub := `#!/bin/sh
printf '%s %s\n' "$2" "$4" >> "$PRIVACY_TEST_LOG"
if [ "$2" = DP-2 ] && [ ! -f "$PRIVACY_TEST_RETRY" ]; then
    : > "$PRIVACY_TEST_RETRY"
    exit 1
fi
`
	if err := os.WriteFile(filepath.Join(dir, "xrandr"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	privacyMu.Lock()
	privacyActive = true
	blackoutOutputs = map[string]string{"DP-1": "0.800", "DP-2": "0.650"}
	privacyMu.Unlock()
	SetPrivacyBlackout(false)

	deadline := time.Now().Add(5 * time.Second)
	for {
		privacyMu.Lock()
		running, pending := privacyRetrying, len(blackoutOutputs)
		privacyMu.Unlock()
		if !running {
			if pending != 0 {
				t.Fatal("display still awaiting restore")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("restore retry did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	calls, err := os.ReadFile(os.Getenv("PRIVACY_TEST_LOG"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(calls); got != "DP-1 0.800\nDP-2 0.650\nDP-2 0.650\n" && got != "DP-2 0.650\nDP-1 0.800\nDP-2 0.650\n" {
		t.Fatalf("unexpected X11 restore calls: %q", got)
	}
}

func TestMutterPartialRestoreKeepsFailedCRTC(t *testing.T) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	old := runMutterGamma
	defer func() { runMutterGamma = old; waylandMutterCrtcs = nil }()
	retry := true
	runMutterGamma = func(mode string, undo privacyUndo) ([]byte, error) {
		if mode == "snapshot" {
			return []byte(`{"27":[[1,2],[2,7],[0,65535]],"63":[[3,4],[4,5],[6,7]]}`), nil
		}
		if undo.Kind != "mutter-display" || undo.Target != "27" && undo.Target != "63" {
			t.Fatalf("unexpected target %+v", undo)
		}
		if undo.Target == "27" && undo.Value != "[[1,2],[2,7],[0,65535]]" {
			t.Fatal("altered original calibration")
		}
		if mode == "restore" && undo.Target == "63" && retry {
			retry = false
			return nil, errors.New("busy")
		}
		return nil, nil
	}
	if err := blackoutMutter(recordPrivacyUndo); err != nil {
		t.Fatal(err)
	}
	if restoreLinuxPrivacyLocked() || len(waylandMutterCrtcs) != 1 || waylandMutterCrtcs["63"].Value != "[[3,4],[4,5],[6,7]]" {
		t.Fatalf("pending LUTs %v", waylandMutterCrtcs)
	}
	if !restoreLinuxPrivacyLocked() || len(waylandMutterCrtcs) != 0 {
		t.Fatal("failed restore retry")
	}
}

func TestMutterBlackoutRollsBackWhenRegistrationFails(t *testing.T) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	old := runMutterGamma
	defer func() { runMutterGamma = old; waylandMutterCrtcs = nil }()
	var calls []string
	runMutterGamma = func(mode string, undo privacyUndo) ([]byte, error) {
		if mode == "snapshot" {
			return []byte(`{"1":[[1],[2],[3]],"2":[[4],[5],[6]],"3":[[7],[8],[9]]}`), nil
		}
		calls = append(calls, mode+undo.Target)
		return nil, nil
	}
	failed := errors.New("recovery unavailable")
	err := blackoutMutter(func(undo privacyUndo) error {
		if undo.Target == "3" {
			return failed
		}
		return nil
	})
	want := []string{"blackout1", "blackout2", "restore2", "restore1"}
	if !errors.Is(err, failed) || !slices.Equal(calls, want) || len(waylandMutterCrtcs) != 0 {
		t.Fatalf("rollback: err=%v, calls=%v, pending=%v", err, calls, waylandMutterCrtcs)
	}
}
