package hostagent

import (
	"os"
	"path/filepath"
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
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("PRIVACY_TEST_RETRY", filepath.Join(dir, "retry"))
	stub := `#!/bin/sh
case "$8" in
    *.GetCurrentState) printf '(uint32 1,)\n' ;;
    *.SetCrtcGamma)
        if [ "${10}" = 2 ] && [ ! -f "$PRIVACY_TEST_RETRY" ]; then
            : > "$PRIVACY_TEST_RETRY"
            exit 1
        fi
        ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gdbus"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	privacyMu.Lock()
	defer privacyMu.Unlock()
	waylandMutterCrtcs = []uint32{1, 2}
	defer func() { waylandMutterCrtcs = nil }()
	if restoreLinuxPrivacyLocked() || len(waylandMutterCrtcs) != 1 || waylandMutterCrtcs[0] != 2 {
		t.Fatalf("expected only CRTC 2 to remain pending, got %v", waylandMutterCrtcs)
	}
	if !restoreLinuxPrivacyLocked() {
		t.Fatalf("retry did not restore remaining CRTC: %v", waylandMutterCrtcs)
	}
}
