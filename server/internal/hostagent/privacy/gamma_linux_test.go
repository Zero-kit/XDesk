package privacy

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestGammaOwnership(t *testing.T) {
	original := gammaTable{{5, 2}, {3, 4}, {1, 2}}
	current := original
	target := gammaTarget{read: func() (gammaTable, error) { return current, nil }, write: func(v gammaTable) error { current = v; return nil }}
	apply := func(mode string) error { return target.change(t.Context(), mode, original) }
	if err := apply("blackout"); err != nil || current[0][0] != 0 {
		t.Fatal(current, err)
	}
	if err := apply("restore"); err != nil || !current.equal(original) {
		t.Fatal(current, err)
	}
	current = gammaTable{{7, 2}, {3, 4}, {1, 2}}
	if apply("blackout") == nil || apply("restore") != nil || current[0][0] != 7 {
		t.Fatal("overwrote newer calibration")
	}
	current = original
	target.write = func(gammaTable) error { return nil }
	if apply("blackout") == nil {
		t.Fatal("unconfirmed change")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if target.change(ctx, "blackout", original) != context.Canceled {
		t.Fatal("late write")
	}
}

// Run only inside an explicitly isolated virtual display.
func TestXvfbGammaRoundTrip(t *testing.T) {
	if os.Getenv("XDESK_TEST_ISOLATED_XVFB") != "1" {
		t.Skip("requires disposable Xvfb display")
	}
	before, err := runX11Gamma("snapshot", privacyUndo{})
	if err != nil || len(before) == 0 {
		t.Fatal(err)
	}
	for id, table := range before {
		zero := make([]uint16, len(table[0]))
		black := gammaTable{zero, zero, zero}
		if table.equal(black) {
			t.Fatal("set a nonzero Xvfb calibration before running this test")
		}
		data, _ := json.Marshal(table)
		undo := privacyUndo{Kind: "x11-gamma", Target: id, Value: string(data)}
		restore := func() error { return applyPrivacyUndo(undo) }
		if exe := os.Getenv("XDESK_TEST_HOST_BINARY"); exe != "" {
			restore = registerTestRecovery(t, exe, undo)
		}
		if _, err := runX11Gamma("blackout", undo); err != nil {
			t.Fatal(err)
		}
		during, err := runX11Gamma("snapshot", privacyUndo{})
		if err != nil || !during[id].equal(black) {
			t.Fatal("blackout", err)
		}
		if err := restore(); err != nil {
			t.Fatal(err)
		}
		after, err := runX11Gamma("snapshot", privacyUndo{})
		if err != nil || !table.equal(after[id]) {
			t.Fatal("round trip", err)
		}
		t.Logf("verified %d entries/channel", len(table[0]))
	}
}

// The helper has its own connection and receives only the serialized undo.
// Closing the pipe without a Clear models abrupt loss of its parent.
func registerTestRecovery(t *testing.T, exe string, undo privacyUndo) func() error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, exe, "-privacy-recovery-worker")
	cmd.Env = append(os.Environ(), "XDG_CACHE_HOME="+t.TempDir())
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = pipe.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	})
	var ack [1]byte
	if _, err := io.ReadFull(out, ack[:]); err != nil || ack[0] != 1 {
		t.Fatal("worker not ready", err)
	}
	if err := json.NewEncoder(pipe).Encode(undo); err != nil {
		t.Fatal(err)
	}
	return func() error {
		if err := pipe.Close(); err != nil {
			return err
		}
		return cmd.Wait()
	}
}
