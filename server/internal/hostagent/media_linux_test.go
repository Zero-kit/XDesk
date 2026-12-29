//go:build linux && !android && cgo && xdesk_media

package hostagent

import (
	"context"
	"github.com/pion/webrtc/v4/pkg/media"
	"os"
	"testing"
	"time"
)

type mediaTestSink struct {
	t      *testing.T
	cancel context.CancelFunc
	rates  chan int
	frames int
}

func (s *mediaTestSink) WriteSample(sample media.Sample) error {
	s.frames++
	if s.frames <= 2 && !cliDecoderReady(sample.Data, codecH264) {
		s.t.Error("missing SPS/PPS/IDR at stream or rate boundary")
	}
	if s.frames == 1 {
		s.rates <- 600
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
	sink := &mediaTestSink{t: t, cancel: cancel, rates: rates}
	var reported []int
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{bitrate: rates})
	ctx = context.WithValue(ctx, captureCallbackKey{}, func(s captureState) { reported = append(reported, s.Bitrate) })
	if !tryMediaX11(ctx, sink, 15, 1200) || sink.frames != 4 || len(reported) != 2 || reported[0] != 1200 || reported[1] != 600 {
		t.Fatalf("frames %d rates %v", sink.frames, reported)
	}
}
