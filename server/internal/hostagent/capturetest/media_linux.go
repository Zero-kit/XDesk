//go:build linux && !android && cgo

package capturetest

import (
	"context"
	"testing"

	"github.com/pion/webrtc/v4/pkg/media"
	"xdesk/server/internal/stream"
)

// MediaSink checks the first frame before and after a bitrate change.
type MediaSink struct {
	T      *testing.T
	Cancel context.CancelFunc
	Frames int
}

func (s *MediaSink) WriteSample(sample media.Sample) error {
	s.Frames++
	if s.Frames <= 2 && !stream.DecoderAccessUnitReady(sample.Data, false) {
		s.T.Error("missing SPS/PPS/IDR at stream or rate boundary")
	}

	if s.Frames >= 4 {
		s.Cancel()
	}
	return nil
}
