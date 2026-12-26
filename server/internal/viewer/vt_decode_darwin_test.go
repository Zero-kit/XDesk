//go:build darwin && cgo

package viewer

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Uses only synthetic frames and a detached layer. No screen capture or
// changes to the user's display settings.
func TestVTDecoderDynamicRange(t *testing.T) {
	ffmpeg := os.Getenv("XDESK_TEST_FFMPEG")
	if ffmpeg == "" {
		t.Skip("set XDESK_TEST_FFMPEG for the VideoToolbox fixture")
	}
	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"avc", "hdr", "untagged"} {
		args := []string{"-loglevel", "error", "-f", "lavfi", "-i", "color=c=red:s=640x360:r=30", "-vframes", "1", "-threads", "1", "-filter_threads", "1"}
		if name == "avc" {
			args = append(args, "-pix_fmt", "yuv420p", "-c:v", "libx264", "-f", "h264")
		} else {
			params := "pools=none:frame-threads=1:log-level=error"
			if name == "hdr" {
				params += ":colorprim=9:transfer=16:colormatrix=9"
			}
			args = append(args, "-pix_fmt", "yuv420p10le", "-c:v", "libx265", "-x265-params", params, "-f", "hevc")
		}
		path := filepath.Join(dir, name)
		if data, err := exec.Command(ffmpeg, append(args, path)...).CombinedOutput(); err != nil {
			t.Fatalf("%s fixture: %v %s", name, err, data)
		}
		paths = append(paths, path)
	}
	fixture := buildVTFixture(t, dir)
	data, err := exec.Command(fixture, paths...).CombinedOutput()
	t.Logf("%s", data)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 77 {
		t.Skip("HEVC hardware unavailable")
	}
	if err != nil {
		t.Fatal(err)
	}
}

func buildVTFixture(t *testing.T, dir string) string {
	t.Helper()
	fixture := filepath.Join(dir, "vt")
	args := []string{"-fobjc-arc", "-Wno-incomplete-implementation", "-mmacosx-version-min=12.0", "-I.", "testdata/vt_decode.m", "-o", fixture}
	for _, framework := range []string{"AVFoundation", "Cocoa", "CoreMedia", "VideoToolbox", "QuartzCore", "CoreVideo", "IOSurface"} {
		args = append(args, "-framework", framework)
	}
	if data, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v %s", err, data)
	}
	return fixture
}

func TestVTDecoderFailureRouting(t *testing.T) {
	fixture := buildVTFixture(t, t.TempDir())
	if data, err := exec.Command(fixture, "errors").CombinedOutput(); err != nil {
		t.Fatalf("decoder errors: %v %s", err, data)
	}
}
