//go:build linux || darwin

package linuxclipboard

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestPNGToolSelection(t *testing.T) {
	d := t.TempDir()
	t.Setenv("PATH", d)
	t.Setenv("WAYLAND_DISPLAY", "")
	if Available() {
		t.Fatal("reported image support without installed tools")
	}
	t.Setenv("XDESK_FIXTURE", filepath.Join(d, "selection"))
	png := []byte("\x89PNG\r\n\x1a\nfixture")
	for _, tool := range []string{"xclip", "wl-copy", "wl-paste"} {
		if err := os.WriteFile(filepath.Join(d, tool), []byte(`#!/bin/sh
case "$*" in
  "-selection clipboard -t image/png -i"|"--type image/png") /bin/cat > "$XDESK_FIXTURE";;
  "-selection clipboard -t image/png -o"|"--no-newline --type image/png") /bin/cat "$XDESK_FIXTURE";;
  *) exit 1;;
esac
`), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, display := range []string{"", "wayland-1"} {
		t.Setenv("WAYLAND_DISPLAY", display)
		if !Available() || !WritePNG(png) {
			t.Fatalf("missing image clipboard for %q", display)
		}
		if data, ok := ReadPNG(); !ok || !bytes.Equal(data, png) {
			t.Fatal("image clipboard roundtrip failed")
		}
	}
	if err := os.Remove(filepath.Join(d, "wl-paste")); err != nil {
		t.Fatal(err)
	}
	for _, write := range []bool{true, false} {
		if cmd := imageCommand(t.Context(), write); cmd == nil || filepath.Base(cmd.Path) != "xclip" {
			t.Fatalf("clipboard did not use its matching X11 fallback (write=%t)", write)
		}
	}
	if err := os.WriteFile(os.Getenv("XDESK_FIXTURE"), []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadPNG(); ok {
		t.Fatal("non-image data was sent")
	}
}
