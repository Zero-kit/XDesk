package hostagent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/rtpsend"
	"xdesk/server/internal/stream"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

type rtcWriter struct {
	*webrtc.TrackLocalStaticRTP
	sent          *atomic.Uint64
	mu            sync.Mutex
	clock         rtpsend.Clock
	packets       rtp.Packetizer
	codec         string
	codecMismatch atomic.Bool
	ctx           context.Context
	video         *rtcVideoQueue
}

func newRTCWriter(ctx context.Context, audio bool, codec string) (*rtcWriter, error) {
	id, mime, rate := "video", webrtc.MimeTypeH264, uint32(90000)
	var payloader rtp.Payloader = &codecs.H264Payloader{}
	if audio {
		id, mime, rate = "audio", webrtc.MimeTypeOpus, 48000
		payloader = &codecs.OpusPayloader{}
		codec = ""
	} else if codec == codecAV1 {
		mime = webrtc.MimeTypeAV1
		payloader = &stream.AV1Payloader{}
	} else if codec == codecHEVC {
		mime = webrtc.MimeTypeH265
		payloader = &rtpsend.H265Payloader{}
	}
	track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: mime, ClockRate: rate}, id, "xdesk-stream")
	if err != nil {
		return nil, err
	}
	w := &rtcWriter{
		TrackLocalStaticRTP: track,
		clock:               rtpsend.NewClock(rate),
		packets:             rtp.NewPacketizer(1024, 0, 0, payloader, rtp.NewRandomSequencer(), rate),
		codec:               codec,
		ctx:                 ctx,
	}

	if !audio && ctx != nil {
		w.video = &rtcVideoQueue{av1: codec == codecAV1, wake: make(chan struct{}, 1)}
	}
	return w, nil
}

func (w *rtcWriter) PreferHEVC() bool {
	return w.codec == codecHEVC
}

func (w *rtcWriter) IsLockedHEVC() bool {
	return w.codec == codecHEVC
}

func (w *rtcWriter) SetActiveCodec(hevc bool) {
	w.SetActiveCodecName(capture.AnnexBCodec(hevc))
}

func (w *rtcWriter) SetActiveCodecName(codec string) {
	w.codecMismatch.Store(codec != w.codec)
}

func (w *rtcWriter) WriteSample(s media.Sample) error { return w.WriteTracked(s, nil) }

func (w *rtcWriter) WriteTracked(s media.Sample, first *atomic.Bool) error {
	if len(s.Data) == 0 {
		return nil
	}
	if w.codecMismatch.Load() {
		return errors.New("capture codec differs from negotiated RTP codec")
	}
	if w.video != nil {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		w.video.enqueueTracked(s.Data, w.codec == codecHEVC, first)
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.packets.SkipSamples(w.clock.Advance(time.Now()))
	packets := w.packets.Packetize(s.Data, 0)
	for _, pkt := range packets {
		if err := w.WriteRTP(pkt); err != nil {
			return err
		}
	}
	if w.sent != nil {
		w.sent.Add(1)
	}
	return nil
}
