package privacy

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestX11BlackoutRetriesOnlyFailedOutputs(t *testing.T) {
	var calls []string
	old := runX11Gamma
	defer func() { runX11Gamma = old }()
	runX11Gamma = func(mode string, undo privacyUndo) (map[string]gammaTable, error) {
		calls = append(calls, undo.Target)
		if undo.Target == "DP-2" && len(calls) < 3 {
			return nil, errors.New("busy")
		}
		return nil, nil
	}
	privacyMu.Lock()
	privacyActive = true
	pendingGamma = map[string]privacyUndo{
		"DP-1": {Kind: "x11-gamma", Target: "DP-1"},
		"DP-2": {Kind: "x11-gamma", Target: "DP-2"},
	}
	privacyMu.Unlock()
	Blackout(false)

	deadline := time.Now().Add(5 * time.Second)
	for {
		privacyMu.Lock()
		running, pending := privacyRetrying, len(pendingGamma)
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
	if len(calls) != 3 || calls[2] != "DP-2" || calls[0] == calls[1] {
		t.Fatalf("unexpected retries %v", calls)
	}
}

func TestMutterPartialRestoreKeepsFailedCRTC(t *testing.T) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	old := runMutterGamma
	defer func() { runMutterGamma = old; pendingGamma = nil }()
	retry := true
	runMutterGamma = func(mode string, undo privacyUndo) (map[string]gammaTable, error) {
		if mode == "snapshot" {
			return map[string]gammaTable{"27": {{1, 2}, {2, 7}, {0, 65535}}, "63": {{3, 4}, {4, 5}, {6, 7}}}, nil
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
	if err := blackoutGamma("mutter-display", runMutterGamma, recordPrivacyUndo); err != nil {
		t.Fatal(err)
	}
	if restoreLinuxPrivacyLocked() || len(pendingGamma) != 1 || pendingGamma["63"].Value != "[[3,4],[4,5],[6,7]]" {
		t.Fatalf("pending LUTs %v", pendingGamma)
	}
	if !restoreLinuxPrivacyLocked() || len(pendingGamma) != 0 {
		t.Fatal("failed restore retry")
	}
}

func TestMutterBlackoutRollsBackWhenRegistrationFails(t *testing.T) {
	privacyMu.Lock()
	defer privacyMu.Unlock()
	old := runMutterGamma
	defer func() { runMutterGamma = old; pendingGamma = nil }()
	var calls []string
	runMutterGamma = func(mode string, undo privacyUndo) (map[string]gammaTable, error) {
		if mode == "snapshot" {
			return map[string]gammaTable{"1": {{1}, {2}, {3}}, "2": {{4}, {5}, {6}}, "3": {{7}, {8}, {9}}}, nil
		}
		calls = append(calls, mode+undo.Target)
		return nil, nil
	}
	failed := errors.New("recovery unavailable")
	err := blackoutGamma("mutter-display", runMutterGamma, func(undo privacyUndo) error {
		if undo.Target == "3" {
			return failed
		}
		return nil
	})
	want := []string{"blackout1", "blackout2", "restore2", "restore1"}
	if !errors.Is(err, failed) || !slices.Equal(calls, want) || len(pendingGamma) != 0 {
		t.Fatalf("rollback: err=%v, calls=%v, pending=%v", err, calls, pendingGamma)
	}
}
