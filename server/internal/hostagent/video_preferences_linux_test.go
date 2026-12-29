package hostagent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/capture"
)

func TestVideoPreferencesRecheckDisplayAfterRefreshQuery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DISPLAY", ":fixture")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDESK_FIXTURE_DIR", dir)
	const xrandr = `#!/bin/sh
hz=120
if [ ! -f "$XDESK_FIXTURE_DIR/queried" ]; then
    : > "$XDESK_FIXTURE_DIR/queried"
    while [ ! -f "$XDESK_FIXTURE_DIR/proceed" ]; do sleep 0.01; done
    hz=60
fi
printf 'DP-1 connected primary\n  1920x1080 %s*\n' "$hz"
`
	if err := os.WriteFile(filepath.Join(dir, "xrandr"), []byte(xrandr), 0700); err != nil {
		t.Fatal(err)
	}
	proceed := filepath.Join(dir, "proceed")
	ps := &peerSession{rootCtx: t.Context(), capDone: make(chan struct{}), targetFPS: 60, applied: capture.State{FPS: 60}}
	done := make(chan struct{})
	var restart bool
	go func() {
		defer close(done)
		restart = new(Agent).applyVideoPreferences(ps, videoPreferences{FPSCap: 120})
	}()
	defer func() {
		_ = os.WriteFile(proceed, nil, 0600)
		<-done
	}()
	deadline := time.Now().Add(750 * time.Millisecond)
	for {
		if _, err := os.Stat(filepath.Join(dir, "queried")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("xrandr fixture was not called")
		}
		time.Sleep(time.Millisecond)
	}
	if !ps.capLock.TryLock() {
		t.Fatal("display refresh query holds the capture lock")
	}
	ps.activeDisplayID = 1
	ps.capDone = make(chan struct{})
	ps.capLock.Unlock()
	if err := os.WriteFile(proceed, nil, 0600); err != nil {
		t.Fatal(err)
	}
	<-done
	if !restart {
		t.Fatal("refresh rate of the retired capture suppressed restart")
	}
}
