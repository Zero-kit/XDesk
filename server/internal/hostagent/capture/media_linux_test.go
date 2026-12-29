//go:build linux && !android && cgo

package capture_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xdesk/server/internal/hostagent"
	"xdesk/server/internal/hostagent/adaptation"
	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/capturetest"
)

// Keep the real C11 loader in a separate test binary from Viewer. Linking
// Viewer's system libavcodec first can shadow the encoder's private FFmpeg
// when both libraries have the same SONAME.
func TestMediaX11Retune(t *testing.T) {
	if os.Getenv("XDESK_TEST_X11") != "1" {
		t.Skip("requires an isolated Xvfb display")
	}
	t.Setenv("XDESK_MEDIA_X11", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	rates := make(chan int, 1)
	sink := &capturetest.MediaSink{T: t, Cancel: cancel}
	var reported []int
	ctx = capture.WithOptions(ctx, capture.Options{Bitrate: rates})
	ctx = capture.WithObserver(ctx, func(s capture.State) {
		if !strings.HasPrefix(s.Pipeline, "X11 + xdesk_media (") || s.EncodedCodec != capture.H264 || s.FPS != 15 {
			t.Errorf("unexpected capture route: %+v", s)
			cancel()
			return
		}
		reported = append(reported, s.Bitrate)
		if len(reported) == 1 {
			abr := adaptation.New(2400)
			now := time.Now()
			for _, loss := range []float64{0, 1} {
				if _, changed := abr.ObserveLoss(loss, now); changed {
					t.Error("unexpected cut")
				}
			}
			next, changed := abr.ObserveLoss(5, now)
			if !changed || next != 1800 {
				t.Error("expected 25% congestion cut")
			}
			capture.SendLatestBitrate(rates, next)
		}
	})
	hostagent.StartScreenCapture(ctx, sink, 15, 2400)
	if sink.Frames != 4 || len(reported) != 2 || reported[0] != 2400 || reported[1] != 1800 {
		t.Fatalf("frames %d rates %v", sink.Frames, reported)
	}
}

func TestMediaX11LibraryFallback(t *testing.T) {
	if os.Getenv("XDESK_TEST_X11") != "1" {
		t.Skip("requires isolated Xvfb")
	}
	t.Setenv("XDESK_MEDIA_X11", "1")
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.so")
	cc := exec.Command("cc", "-shared", "-fPIC", "-x", "c", "-", "-o", bad)
	cc.Stdin = strings.NewReader("int xdesk_media_abi_version(void){return 99;}")
	if out, err := cc.CombinedOutput(); err != nil {
		t.Fatalf("build wrong ABI fixture: %v %s", err, out)
	}
	for _, path := range []string{"relative.so", filepath.Join(dir, "missing.so"), bad} {
		t.Setenv("XDESK_MEDIA_LIBRARY", path)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		sink := &capturetest.MediaSink{T: t, Cancel: cancel}
		used := capture.TryMediaX11(ctx, sink, 30, 2400)
		cancel()
		if used || sink.Frames != 0 {
			t.Fatal("unsupported library claimed the capture route")
		}
	}
}
