//go:build linux && !android && cgo

package hostagent

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWaylandCursorMetadata(t *testing.T) {
	flags, err := exec.Command("pkg-config", "--cflags", "libpipewire-0.3").Output()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cursor")
	args := append([]string{"-std=gnu11", "-O1", "-pthread", "-I.", "testdata/wayland_cursor.c", "-ldl", "-o", path}, strings.Fields(string(flags))...)
	if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile cursor fixture: %v %s", err, out)
	}
	if out, err := exec.Command(path).CombinedOutput(); err != nil {
		t.Fatalf("cursor fixture: %v %s", err, out)
	}
}
