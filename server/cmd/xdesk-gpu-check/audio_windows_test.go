package main

import (
	"testing"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4/pkg/media"
)

func TestAudioCheckDecodesLongOpusPackets(t *testing.T) {
	d, err := opus.NewDecoderWithOutput(48000, audioCheckChannels)
	if err != nil {
		t.Fatal(err)
	}
	check := audioCheck{decoder: d}
	for _, frames := range []byte{3, 6} {
		// A constant-size packet containing 20 ms CELT silence frames.
		packet := []byte{0xfb, frames}
		for i := byte(0); i < frames; i++ {
			packet = append(packet, 0xff, 0xfe)
		}
		if err := check.WriteSample(media.Sample{Data: packet}); err != nil {
			t.Fatalf("decoding %d ms packet: %v", 20*int(frames), err)
		}
	}
	if check.packets != 2 || check.peak != 0 {
		t.Fatalf("decoded %d silent packets, peak %d", check.packets, check.peak)
	}
}
