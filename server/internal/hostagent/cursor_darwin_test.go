//go:build darwin && cgo

package hostagent

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMacCursorCapture(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "cursor")
	cmd := exec.CommandContext(t.Context(), "clang", "-fobjc-arc", "-fblocks", "-I.",
		"-framework", "AppKit", "-framework", "CoreGraphics", "testdata/cursor_rgba.m", "cursor_darwin.m", "-o", fixture)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile cursor fixture: %v\n%s", err, output)
	}
	if output, err := exec.CommandContext(t.Context(), fixture).CombinedOutput(); err != nil {
		t.Fatalf("macOS cursor capture: %v\n%s", err, output)
	}
}
