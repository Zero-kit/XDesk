//go:build darwin && cgo

package hostagent

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCoreAudioTapPCM(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "tap")
	cmd := exec.CommandContext(t.Context(), "clang", "-fobjc-arc", "-fblocks", "-O1",
		"-framework", "CoreAudio", "-framework", "Foundation", "testdata/audio_tap.m", "-o", fixture)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile PCM fixture: %v\n%s", err, output)
	}
	if output, err := exec.CommandContext(t.Context(), fixture).CombinedOutput(); err != nil {
		t.Fatalf("Core Audio Tap PCM: %v\n%s", err, output)
	}
}
