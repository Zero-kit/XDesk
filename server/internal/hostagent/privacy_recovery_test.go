package hostagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"
)

type recoveryTestPipe struct {
	bytes.Buffer
	broken bool
}

func (p *recoveryTestPipe) Write(b []byte) (int, error) {
	if p.broken {
		return 0, io.ErrClosedPipe
	}
	return p.Buffer.Write(b)
}

func (*recoveryTestPipe) Close() error { return nil }

func TestPrivacyRecoveryReplaysPendingChangesWithoutBlockingClear(t *testing.T) {
	old := &recoveryTestPipe{}
	state := privacyRecoveryState{enabled: true, input: old}
	unexpectedStart := func() (io.WriteCloser, error) { return nil, errors.New("unexpected startup") }
	audio := privacyUndo{Kind: "pulse-audio", Target: "sink"}
	display := privacyUndo{Kind: "x11-display", Target: "DP-1", Value: "0.75"}
	added := privacyUndo{Kind: "x11-display", Target: "DP-2", Value: "1"}
	for _, undo := range []privacyUndo{audio, display} {
		if err := state.record(undo, unexpectedStart); err != nil {
			t.Fatal(err)
		}
	}
	old.broken = true
	if err := state.record(added, unexpectedStart); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected a failed write, got %v", err)
	}
	next := &recoveryTestPipe{}
	started, ready := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- state.record(added, func() (io.WriteCloser, error) {
			close(started)
			<-ready
			return next, nil
		})
	}()
	<-started
	cleared := make(chan struct{})
	go func() {
		state.clear(audio)
		close(cleared)
	}()
	select {
	case <-cleared:
	case <-time.After(time.Second):
		close(ready)
		t.Fatal("clearing a restored output waited for the worker handshake")
	}
	close(ready)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(next)
	for _, want := range []privacyUndo{display, added} {
		var got privacyUndo
		if err := decoder.Decode(&got); err != nil || got != want {
			t.Fatalf("expected %+v, got %+v (%v)", want, got, err)
		}
	}
	if decoder.More() {
		t.Fatal("worker received an undo for an already restored output")
	}
}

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
