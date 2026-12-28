package hostagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestPrivacyRecoveryKeepsOnlyPendingChangesAfterPipeLoss(t *testing.T) {
	var pipe bytes.Buffer
	enc := json.NewEncoder(&pipe)
	for _, undo := range []privacyUndo{
		{Kind: "x11-display", Target: "DP-1", Value: "0.75"},
		{Kind: "x11-display", Target: "DP-2", Value: "1"},
		{Kind: "x11-display", Target: "DP-2", Clear: true},
		{Kind: "pulse-audio", Target: "sink"},
	} {
		if err := enc.Encode(undo); err != nil {
			t.Fatal(err)
		}
	}
	// A killed host may leave a final partial write. Previous records survive.
	pipe.WriteString(`{"Kind":"x11-display","Target":`)
	calls := make(map[string]int)
	recoverPrivacyPipe(&pipe, func(undo privacyUndo) error {
		calls[undo.Target]++
		if undo.Kind == "x11-display" && undo.Value != "0.75" {
			t.Fatalf("wrong original display brightness: %+v", undo)
		}
		if undo.Target == "sink" && calls["sink"] == 1 {
			return errors.New("sink temporarily unavailable")
		}
		return nil
	}, func(time.Duration) {})
	if len(calls) != 2 || calls["DP-1"] != 1 || calls["sink"] != 2 {
		t.Fatalf("unexpected restore calls: %v", calls)
	}
}

func TestEmergencyPrivacyOffRestoresLocalAudio(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	a.privacyActive.Store(true)
	restores := 0
	a.mute = localMute{active: true, restore: func() error { restores++; return nil }}
	previous := privacyOwner.Swap(a)
	defer privacyOwner.Store(previous)
	emergencyPrivacyOff()
	if a.privacyActive.Load() || a.mute.active || restores != 1 {
		t.Fatal("emergency privacy exit did not restore local audio")
	}
}
