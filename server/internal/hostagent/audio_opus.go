package hostagent

import (
	"context"
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4/pkg/media"
)

// WASAPI may return any number of interleaved stereo frames. The transports
// expect exactly one 20 ms Opus packet per sample.
const opusPCMBytes = 960 * 2 * 2

type opusPacketizer struct {
	encoder *opus.Encoder
	pcm     [opusPCMBytes]byte
	used    int
	silent  int
}

func newOpusPacketizer() (*opusPacketizer, error) {
	enc, err := opus.NewEncoder(opus.WithSampleRate(48000), opus.WithChannels(2), opus.WithBitrate(96000), opus.WithVBR(true))
	if err != nil {
		return nil, err
	}
	return &opusPacketizer{encoder: enc}, nil
}

func (p *opusPacketizer) push(data []byte, track SampleWriter) error {
	for len(data) > 0 {
		n := copy(p.pcm[p.used:], data)
		p.used += n
		data = data[n:]
		if p.used < len(p.pcm) {
			continue
		}
		p.used = 0
		// Drain the Opus lookahead before suppressing sustained digital silence.
		if p.pcm == [opusPCMBytes]byte{} {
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

// Cancel the capture process even when it is blocked waiting for PCM. Wait
// for shutdown before allowing a new reader on the same session.
func (ps *peerSession) runAudio(ctx context.Context) {
	for ctx.Err() == nil {
		if ps.audioMuted.Load() || ps.standby.Load() {
			select {
			case <-ctx.Done():
				return
			case <-ps.audioChange:
				continue
			}
		}
		child, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); StartAudioCapture(child, sessionAudioWriter{ps}) }()
		select {
		case <-ctx.Done():
		case <-ps.audioChange:
		case <-done:
			select {
			case <-ctx.Done():
			case <-ps.audioChange:
			case <-time.After(3 * time.Second):
			}
		}
		cancel()
		<-done
	}
}
