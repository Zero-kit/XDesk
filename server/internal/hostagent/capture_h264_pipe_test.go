package hostagent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/capturepipe"
	"xdesk/server/internal/hostagent/encode"
)

func TestCapturePipeFirstFrameTimeoutIncludesStderr(t *testing.T) {
	const diagnostic = "fixture: capture permission denied"
	if len(os.Args) > 2 && os.Args[len(os.Args)-2] == "ivf" {
		_, _ = os.Stderr.WriteString(diagnostic + "\n")
		time.Sleep(20 * time.Second)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{autoAV1: true, av1: true})
	args := []string{"-test.run=^TestCapturePipeFirstFrameTimeoutIncludesStderr$", "--", "ivf", "pipe:1"}
	err := streamVideoProcess(ctx, os.Args[0], args, capturepipe.ReadAVI, &recordingSampleWriter{}, 60)
	if err == nil || !strings.Contains(err.Error(), "timed out before its first frame") ||
		!strings.Contains(err.Error(), diagnostic) {
		t.Fatalf("expected first-frame timeout with stderr, got %v", err)
	}
}

func TestCapturePipeCancelIdleProducer(t *testing.T) {
	const helper = "xdesk-quiet-video-source"
	if os.Args[len(os.Args)-1] == helper {
		_, _ = os.Stdout.WriteString("00dc\x06\x00\x00\x00\x00\x00\x00\x01\x41\x80")
		time.Sleep(20 * time.Second)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	w := &recordingSampleWriter{}
	// Stop immediately after the only frame. A parser that waits for another
	// picture before delivery will hit its startup timeout instead.
	track := &confirmedWriter{SampleWriter: w, confirm: func([]byte) { cancel() }}
	args := []string{"-test.run=^TestCapturePipeCancelIdleProducer$", "-test.v=false", "--", helper}
	err := streamVideoProcess(ctx, os.Args[0], args, capturepipe.ReadAVI, track, 60)
	if !errors.Is(err, context.Canceled) || len(w.samples) != 1 {
		t.Fatalf("received %d frames, err=%v", len(w.samples), err)
	}
}

func TestFFmpegVFRPipe(t *testing.T) {
	bin := os.Getenv("XDESK_TEST_FFMPEG")
	if bin == "" {
		t.Skip("set XDESK_TEST_FFMPEG to exercise real VFR capture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	w := &recordingSampleWriter{}
	args := []string{"-hide_banner", "-nostats", "-loglevel", "error", "-f", "lavfi", "-i", "color=duration=2:size=1280x720:rate=60", "-c:v", "libx264", "-tune", "zerolatency", "-bf", "0", "-vf", encode.IdleFilter(60), "-force_key_frames", encode.IdleKeyframes}
	if err := streamFFmpegH264(ctx, bin, args, w, 60); err != nil {
		t.Fatal(err)
	}
	if len(w.samples) != 2 || !decoderReady(w.samples[0], false) || !bytes.HasPrefix(w.samples[1], []byte{0, 0, 0, 1}) {
		t.Fatalf("expected two complete Annex B pictures for 120 identical inputs, got %d", len(w.samples))
	}
}
