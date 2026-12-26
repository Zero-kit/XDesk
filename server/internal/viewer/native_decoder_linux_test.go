//go:build linux && !android && cgo

package viewer

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxDecoderFailureRouting(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "decode")
	cflags, err := exec.Command("pkg-config", "--cflags", "sdl2", "libavcodec", "libavutil").Output()
	if err != nil {
		t.Fatal(err)
	}
	args := append(strings.Fields(string(cflags)), "-std=gnu11", "-O1", "-ffunction-sections", "-fdata-sections", "-Wl,--gc-sections", "-pthread", "-I.", "testdata/linux_decode.c", "-o", fixture)
	if data, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile headless decoder fixture: %v %s", err, data)
	}
	if data, err := exec.Command(fixture).CombinedOutput(); err != nil {
		t.Fatalf("decoder recovery: %v %s", err, data)
	}
}
