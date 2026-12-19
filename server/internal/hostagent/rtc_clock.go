package hostagent

import (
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

type rtcWriter struct {
	*webrtc.TrackLocalStaticRTP
	sent    *atomic.Uint64
	mu      sync.Mutex
	clock   mediaClock
	packets rtp.Packetizer
}

func newRTCWriter(audio bool) (*rtcWriter, error) {
	id, mime, rate := "video", webrtc.MimeTypeH264, uint32(90000)
	var payloader rtp.Payloader = &codecs.H264Payloader{}
	if audio {
		id, mime, rate = "audio", webrtc.MimeTypeOpus, 48000
		payloader = &codecs.OpusPayloader{}
	}
	track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: mime}, id, "xdesk-stream")
	if err != nil {
		return nil, err
	}
	return &rtcWriter{TrackLocalStaticRTP: track, clock: mediaClock{rate: rate}, packets: rtp.NewPacketizer(1024, 0, 0, payloader, rtp.NewRandomSequencer(), rate)}, nil
}
func (w *rtcWriter) WriteSample(s media.Sample) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.packets.SkipSamples(w.clock.advance(time.Now()))
	packets := w.packets.Packetize(s.Data, 0)
	// Pace large video bursts (e.g. 150-400 packet IDR frames on LAN) so back-to-back
	// UDP writes don't overflow the OS socket ring buffer and trigger NACK/PLI stutter loops.
	pace := w.clock.rate == 90000 && len(packets) > 20
	for i, pkt := range packets {
		if err := w.WriteRTP(pkt); err != nil {
			return err
		}
		if pace && (i+1)%16 == 0 && i+1 < len(packets) {
			time.Sleep(150 * time.Microsecond)
		}
	}
	if len(packets) > 0 && w.sent != nil {
		w.sent.Add(1)
	}
	return nil
}
