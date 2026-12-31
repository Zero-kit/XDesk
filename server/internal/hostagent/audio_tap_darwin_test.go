//go:build darwin && cgo

package hostagent

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCoreAudioTapPCM(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "tap")
	cmd := exec.CommandContext(t.Context(), "clang", "-fobjc-arc", "-fblocks", "-O1",
		"-framework", "CoreAudio", "-framework", "AudioToolbox", "-framework", "Foundation", "testdata/audio_tap.m", "-o", fixture)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile PCM fixture: %v\n%s", err, output)
	}
	for _, wake := range []string{"0", "1"} {
		run := exec.CommandContext(t.Context(), fixture)
		run.Env = append(os.Environ(), "XDESK_COREAUDIO_TAP_WAKE="+wake)
		if output, err := run.CombinedOutput(); err != nil {
			t.Fatalf("Core Audio Tap PCM (wake=%s): %v\n%s", wake, err, output)
		}
	}
}
