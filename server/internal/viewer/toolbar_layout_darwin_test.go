//go:build darwin && cgo

package viewer

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// Use real AppKit font metrics without opening a window or a remote session.
func TestDarwinHUDLayout(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "hud_layout")
	args := []string{"-fobjc-arc", "-I.", "testdata/hud_layout.m", "ui_style_darwin.m", "ui_metrics_darwin.m",
		"-framework", "Cocoa", "-framework", "QuartzCore", "-o", bin}
	if data, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile HUD fixture: %v %s", err, data)
	}
	if data, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("HUD geometry: %v %s", err, data)
	}
}
