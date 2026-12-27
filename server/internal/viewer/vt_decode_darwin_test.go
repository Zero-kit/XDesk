//go:build darwin && cgo

package viewer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestVTDecoderBurst(t *testing.T) {
	ffmpeg := os.Getenv("XDESK_TEST_FFMPEG")
	if ffmpeg == "" {
		t.Skip("set XDESK_TEST_FFMPEG for the VideoToolbox fixture")
	}
	// A single keyframe followed by dependent frames that arrive together.
	// The last frame is white, so presenting the initial black IDR cannot pass.
	dir := t.TempDir()
	stream, err := exec.Command(ffmpeg, "-loglevel", "error", "-f", "lavfi", "-i",
		"color=black:s=320x180:r=60,drawbox=c=white:t=fill:enable='eq(n,7)'",
		"-vframes", "8", "-threads", "1", "-filter_threads", "1", "-pix_fmt", "yuv420p",
		"-c:v", "libx264", "-x264-params", "aud=1:keyint=120:scenecut=0:bframes=0", "-f", "h264", "pipe:1").Output()
	if err != nil {
		t.Fatal(err)
	}
	units := bytes.Split(stream, []byte{0, 0, 0, 1, 9})
	if len(units) != 9 {
		t.Fatalf("expected eight access units, got %d", len(units)-1)
	}
	args := []string{"burst"}
	for i, unit := range units[1:] {
		path := filepath.Join(dir, fmt.Sprint(i))
		if err := os.WriteFile(path, append([]byte{0, 0, 0, 1, 9}, unit...), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	fixture := buildVTFixture(t, dir)
	if data, err := exec.Command(fixture, args...).CombinedOutput(); err != nil {
		t.Fatalf("burst playback: %v %s", err, data)
	}
	if data, err := exec.Command(fixture, "switch", args[1]).CombinedOutput(); err != nil {
		t.Fatalf("handover with delayed main queue: %v %s", err, data)
	}
}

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
	for _, mode := range []string{"errors", "backlog"} {
		if data, err := exec.Command(fixture, mode).CombinedOutput(); err != nil {
			t.Fatalf("decoder %s: %v %s", mode, err, data)
		}
	}
}

func TestMacFrameOwnerGuardsHandover(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true, WaitForPresentation: true}, Callbacks{})
	child := NewSession(Config{WaitForPresentation: true}, Callbacks{})
	root.ctx, root.cancel = context.WithCancel(context.Background())
	child.ctx, child.cancel = context.WithCancel(root.ctx)
	defer root.cancel()
	m := root.handover
	child.cb.OnVideoPresented = func() { root.confirmNativeDirect(child) }
	root.gotFirstFrame.Store(true)
	child.gotFirstFrame.Store(true)
	uiMu.Lock()
	previous, video := uiSession, uiVideo
	uiSession = root
	uiMu.Unlock()
	defer func() {
		uiMu.Lock()
		uiSession, uiVideo = previous, video
		uiMu.Unlock()
		m.mu.Lock()
		if m.render != nil {
			m.render.Stop()
		}
		if m.warm != nil {
			m.warm.Stop()
		}
		m.mu.Unlock()
	}()

	relay := macFrameID()
	if relay == 0 || relay != macFrameID() {
		t.Fatal("unstable decoder owner")
	}
	m.active.Store(child)
	m.render = time.NewTimer(time.Hour)
	// An old AppKit callback can run both before and after the new route
	// has been submitted to the decode queue.
	xdeskViewerPresented(relay)
	direct := macFrameID()
	xdeskViewerPresented(relay)
	xdeskViewerOnRequestKeyframe(relay)
	xdeskViewerOnDecoderUnavailable(relay, 0)
	if relay == direct || m.render == nil || m.warm != nil || child.codecRejected.Load() || child.droppedFrames.Load() != 0 {
		t.Fatal("old relay output changed direct decoder or confirmed direct video")
	}
	xdeskViewerPresented(direct)
	if m.render != nil || m.warm == nil {
		t.Fatal("direct image did not start the observation window")
	}

	m.active.Store(nil)
	resumed := macFrameID()
	if resumed == relay || resumed == direct {
		t.Fatal("warm relay reused an old frame generation")
	}
	xdeskViewerPresented(relay)
	xdeskViewerPresented(direct)
	if root.attempt.Load().watch.presented {
		t.Fatal("old output confirmed the resumed relay")
	}
	xdeskViewerPresented(resumed)
	if !root.attempt.Load().watch.presented {
		t.Fatal("missing relay presentation")
	}
	root.attempt.Store(newAttempt())
	xdeskViewerPresented(resumed)
	if root.attempt.Load().watch.presented || macFrameID() == resumed {
		t.Fatal("reconnect reused an old decoder owner")
	}
}
