//go:build linux && !android && cgo

package hostagent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/adaptation"

	"github.com/pion/webrtc/v4/pkg/media"
)

type mediaTestSink struct {
	t      *testing.T
	cancel context.CancelFunc
	frames int
}

func (s *mediaTestSink) WriteSample(sample media.Sample) error {
	s.frames++
	if s.frames <= 2 && !cliDecoderReady(sample.Data, codecH264) {
		s.t.Error("missing SPS/PPS/IDR at stream or rate boundary")
	}

	if s.frames >= 4 {
		s.cancel()
	}
	return nil
}

func TestMediaX11Retune(t *testing.T) {
	if os.Getenv("XDESK_TEST_X11") != "1" {
		t.Skip("requires an isolated Xvfb display")
	}
	t.Setenv("XDESK_MEDIA_X11", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	rates := make(chan int, 1)
	sink := &mediaTestSink{t: t, cancel: cancel}
	var reported []int
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{bitrate: rates})
	ctx = context.WithValue(ctx, captureCallbackKey{}, func(s captureState) {
		if !strings.HasPrefix(s.Pipeline, "X11 + xdesk_media (") || s.encodedCodec != codecH264 || s.FPS != 15 {
			t.Fatalf("unexpected capture route: %+v", s)
		}
		reported = append(reported, s.Bitrate)
		if len(reported) == 1 {
			ps := &peerSession{applied: s, bitrateCh: rates, abr: adaptation.New(2400)}
			now := time.Now()
			for _, loss := range []float64{0, 1} {
				if _, changed := ps.abr.ObserveLoss(loss, now); changed {
					t.Fatal("unexpected cut")
				}
			}
			next, changed := ps.abr.ObserveLoss(5, now)
			if !changed || next != 1800 {
				t.Fatal("expected 25% congestion cut")
			}
			new(Agent).pushHotBitrate(ps, next)
		}
	})
	StartScreenCapture(ctx, sink, 15, 2400)
	if sink.frames != 4 || len(reported) != 2 || reported[0] != 2400 || reported[1] != 1800 {
		t.Fatalf("frames %d rates %v", sink.frames, reported)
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
		sink := &mediaTestSink{t: t, cancel: cancel}
		used := tryMediaX11(ctx, sink, 30, 2400)
		cancel()
		if used || sink.frames != 0 {
			t.Fatal("unsupported library claimed the capture route")
		}
	}
}
