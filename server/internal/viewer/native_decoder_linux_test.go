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
	flags, err := exec.Command("pkg-config", "--cflags", "--libs", "sdl2", "libavcodec", "libavutil").Output()
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-std=gnu11", "-O1", "-ffunction-sections", "-fdata-sections", "-Wl,--gc-sections", "-pthread", "-I.", "testdata/linux_decode.c", "-o", fixture}, strings.Fields(string(flags))...)
	args = append(args, "-ldl")
	if data, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile headless decoder fixture: %v %s", err, data)
	}
	if data, err := exec.Command(fixture).CombinedOutput(); err != nil {
		t.Fatalf("decoder recovery: %v %s", err, data)
	}
}

func TestLinuxVideoRouteCallbacks(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	child := NewSession(Config{}, Callbacks{})
	root.gotFirstFrame.Store(true)
	child.gotFirstFrame.Store(true)
	linuxUIMu.Lock()
	original, oldRoute := linuxUISess, linuxVideo
	linuxUISess = root
	linuxUIMu.Unlock()
	defer func() {
		linuxUIMu.Lock()
		linuxUISess, linuxVideo = original, oldRoute
		linuxUIMu.Unlock()
	}()

	relay := linuxFrameID("H.265")
	root.attempt.Load().videoEpoch.Add(1)
	root.handover.active.Store(child)
	// A stale decoder can return before the first direct frame is enqueued.
	xdeskLinuxPresented(relay)
	direct := linuxFrameID("H.265")
	xdeskLinuxPresented(relay)
	xdeskLinuxOnDecoderUnavailable(relay, 0)
	if child.attempt.Load().watch.presented || child.codecRejected.Load() || direct == relay {
		t.Fatal("in-flight relay output confirmed or rejected the direct route")
	}
	xdeskLinuxPresented(direct)
	if !child.attempt.Load().watch.presented {
		t.Fatal("direct presentation lost")
	}

	root.handover.active.Store(nil)
	resumed := linuxFrameID("H.265")
	if resumed == direct || resumed == relay || linuxFrameID("H.265") != resumed {
		t.Fatal("warm relay did not acquire a stable new ID")
	}
	changed := linuxFrameID("H.264")
	xdeskLinuxPresented(relay)
	xdeskLinuxOnDecoderUnavailable(relay, 0)
	xdeskLinuxPresented(direct)
	xdeskLinuxOnDecoderUnavailable(direct, 0)
	xdeskLinuxPresented(resumed)
	xdeskLinuxOnDecoderUnavailable(resumed, 0)
	if root.attempt.Load().watch.presented || root.codecRejected.Load() {
		t.Fatal("old decoder callback accepted after returning to the relay")
	}
	xdeskLinuxPresented(changed)
	if !root.attempt.Load().watch.presented {
		t.Fatal("resumed presentation lost")
	}
}
