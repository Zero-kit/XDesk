//go:build linux && !android && cgo && xdesk_media

package hostagent

import (
	"context"
	"os"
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
	if !tryMediaX11(ctx, sink, 15, 2400) || sink.frames != 4 || len(reported) != 2 || reported[0] != 2400 || reported[1] != 1800 {
		t.Fatalf("frames %d rates %v", sink.frames, reported)
	}
}
