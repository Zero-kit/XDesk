package hostagent

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4/pkg/media"
)

type opusTestWriter struct{ samples []media.Sample }

func (w *opusTestWriter) WriteSample(s media.Sample) error {
	w.samples = append(w.samples, s)
	return nil
}

func TestOpusLoopbackPackets(t *testing.T) {
	p, err := newOpusPacketizer()
	if err != nil {
		t.Fatal(err)
	}
	w := &opusTestWriter{}
	// Different left and right tones, then an incomplete packet.
	pcm := make([]byte, opusPCMBytes*5+120)
	for i := 0; i < len(pcm)/4; i++ {
		for ch, hz := range []float64{440, 880} {
			s := int16(12000 * math.Sin(2*math.Pi*hz*float64(i)/48000))
			binary.LittleEndian.PutUint16(pcm[i*4+ch*2:], uint16(s))
		}
	}
	for len(pcm) > 0 {
		n := min(441*4, len(pcm))
		if err = p.push(pcm[:n], w); err != nil {
			t.Fatal(err)
		}
		pcm = pcm[n:]
	}
	if len(w.samples) != 5 || p.used != 120 {
		t.Fatal(len(w.samples), p.used)
	}
	d, err := opus.NewDecoderWithOutput(48000, 2)
	if err != nil {
		t.Fatal(err)
	}
	var power [2]float64
	for i, s := range w.samples {
		if s.Duration != 20*time.Millisecond || len(s.Data) == 0 {
			t.Fatal(i, s.Duration)
		}
		out := make([]byte, opusPCMBytes)
		_, stereo, err := d.Decode(s.Data, out)
		if err != nil || !stereo {
			t.Fatal(i, err, stereo)
		}
		for j := 0; j < len(out); j += 2 {
			v := float64(int16(binary.LittleEndian.Uint16(out[j:])))
			power[(j/2)%2] += v * v
		}
	}
	if power[0] == 0 || power[1] == 0 {
		t.Fatal("silent decoded channels", power)
	}
}
