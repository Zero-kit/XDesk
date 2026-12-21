package hostagent

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// Wall time between completed frames, measured with Go's monotonic clock.
// Advancing before packetization accounts for an idle gap on the first frame
// after it, without holding back the last frame to find its duration.
type mediaClock struct {
	rate   uint32
	origin time.Time
	ticks  uint64
}

func (c *mediaClock) advance(now time.Time) uint32 {
	if c.origin.IsZero() {
		c.origin = now
		return 0
	}
	elapsed := now.Sub(c.origin)
	ticks := uint64(elapsed/time.Second)*uint64(c.rate) + uint64(elapsed%time.Second)*uint64(c.rate)/1e9
	if c.rate == 48000 {
		// Keep the exact 20 ms Opus cadence even if WASAPI delivers several
		// packets in a batch. Resynchronize after suspension or device change.
		expected := c.ticks + 960
		if ticks < expected+4800 {
			ticks = expected
		}
	}
	ticks = max(ticks, c.ticks+1)
	delta := ticks - c.ticks
	c.ticks = ticks
	return uint32(delta)
}

// h265Payloader packetizes Annex-B HEVC NAL units per RFC 7798 (Single NAL Unit + FU type 49).
type h265Payloader struct{}

func (p *h265Payloader) Payload(mtu uint16, payload []byte) [][]byte {
	if len(payload) == 0 || mtu < 4 {
		return nil
	}
	nalus := SplitAnnexB(payload)
	if len(nalus) == 0 {
		return nil
	}
	maxSize := int(mtu)
	var out [][]byte
	for _, nalu := range nalus {
		if len(nalu) < 2 {
			continue
		}
		if len(nalu) <= maxSize {
			pkt := make([]byte, len(nalu))
			copy(pkt, nalu)
			out = append(out, pkt)
			continue
		}
		// RFC 7798 §4.4.3 Fragmentation Unit (FU, Type = 49).
		// 2-byte PayloadHdr keeps F, LayerId, TID from original NAL header with Type=49,
		// followed by 1-byte FU header: [S(1) | E(1) | FuType(6)].
		nalType := (nalu[0] >> 1) & 0x3F
		hdr0 := (nalu[0] & 0x81) | (49 << 1)
		hdr1 := nalu[1]
		body := nalu[2:]
		maxFrag := maxSize - 3
		if maxFrag <= 0 {
			continue
		}
		for off := 0; off < len(body); off += maxFrag {
			end := off + maxFrag
			if end > len(body) {
				end = len(body)
			}
			var fuHdr byte = nalType
			if off == 0 {
				fuHdr |= 0x80 // S bit
			}
			if end == len(body) {
				fuHdr |= 0x40 // E bit
			}
			frag := make([]byte, 3+(end-off))
			frag[0] = hdr0
			frag[1] = hdr1
			frag[2] = fuHdr
			copy(frag[3:], body[off:end])
			out = append(out, frag)
		}
	}
	return out
}

type rtcWriter struct {
	*webrtc.TrackLocalStaticRTP
	sent       *atomic.Uint64
	mu         sync.Mutex
	clock      mediaClock
	packets    rtp.Packetizer
	isHEVC     bool
	preferHEVC bool
	activeHEVC atomic.Bool
	ctx        context.Context
	video      *rtcVideoQueue
}

func newRTCWriter(ctx context.Context, audio bool, useHEVC bool) (*rtcWriter, error) {
	id, mime, rate := "video", webrtc.MimeTypeH264, uint32(90000)
	var payloader rtp.Payloader = &codecs.H264Payloader{}
	if audio {
		id, mime, rate = "audio", webrtc.MimeTypeOpus, 48000
		payloader = &codecs.OpusPayloader{}
		useHEVC = false
	} else if useHEVC {
		mime = webrtc.MimeTypeH265
		payloader = &h265Payloader{}
	}
	track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: mime, ClockRate: rate}, id, "xdesk-stream")
	if err != nil {
		return nil, err
	}
	w := &rtcWriter{
		TrackLocalStaticRTP: track,
		clock:               mediaClock{rate: rate},
		packets:             rtp.NewPacketizer(1024, 0, 0, payloader, rtp.NewRandomSequencer(), rate),
		isHEVC:              useHEVC,
		preferHEVC:          useHEVC,
		ctx:                 ctx,
	}
	w.activeHEVC.Store(useHEVC)
	if !audio && ctx != nil {
		w.video = &rtcVideoQueue{wake: make(chan struct{}, 1)}
	}
	return w, nil
}

func (w *rtcWriter) PreferHEVC() bool {
	return w.preferHEVC
}

func (w *rtcWriter) IsLockedHEVC() bool {
	return w.isHEVC
}

func (w *rtcWriter) SetActiveCodec(hevc bool) {
	w.activeHEVC.Store(hevc)
}

func (w *rtcWriter) WriteSample(s media.Sample) error { return w.writeTracked(s, nil) }

func (w *rtcWriter) writeTracked(s media.Sample, first *atomic.Bool) error {
	if len(s.Data) == 0 {
		return nil
	}
	if w.video != nil {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		w.video.enqueueTracked(s.Data, w.isHEVC, first)
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.packets.SkipSamples(w.clock.advance(time.Now()))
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
