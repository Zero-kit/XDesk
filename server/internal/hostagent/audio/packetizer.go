package audio

import (
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4/pkg/media"
)

// WASAPI may return any number of interleaved stereo frames. The transports
// expect exactly one 20 ms Opus packet per sample.
const PCMBytes = 960 * 2 * 2

type Packetizer struct {
	encoder *opus.Encoder
	pcm     [PCMBytes]byte
	used    int
	silent  int
}

func NewPacketizer() (*Packetizer, error) {
	enc, err := opus.NewEncoder(opus.WithSampleRate(48000), opus.WithChannels(2), opus.WithBitrate(96000), opus.WithVBR(true))
	if err != nil {
		return nil, err
	}
	return &Packetizer{encoder: enc}, nil
}

func (p *Packetizer) Push(data []byte, track interface{ WriteSample(media.Sample) error }) error {
	for len(data) > 0 {
		n := copy(p.pcm[p.used:], data)
		p.used += n
		data = data[n:]
		if p.used < len(p.pcm) {
			continue
		}
		p.used = 0
		// Drain the Opus lookahead before suppressing sustained digital silence.
		if p.pcm == [PCMBytes]byte{} {
			if p.silent >= 3 {
				continue
			}
			p.silent++
		} else {
			p.silent = 0
		}
		packet := make([]byte, 1275)
		size, err := p.encoder.Encode(p.pcm[:], packet)
		if err != nil {
			return err
		}
		if err = track.WriteSample(media.Sample{Data: packet[:size], Duration: 20 * time.Millisecond}); err != nil {
			return err
		}
	}
	return nil
}

// DiscardPartial prevents PCM spanning a capture discontinuity.
func (p *Packetizer) DiscardPartial() { p.used = 0 }
