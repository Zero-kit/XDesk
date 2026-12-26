package hostagent

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

func TestWSVideoBackpressureAndRecovery(t *testing.T) {
	for codec, frames := range map[string]struct{ key, delta []byte }{
		codecH264: {[]byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 0x80}, []byte{0, 0, 1, 0x41, 1}},
		codecHEVC: {[]byte{0, 0, 1, 0x40, 1, 0, 0, 1, 0x42, 1, 0, 0, 1, 0x44, 1, 0, 0, 1, 0x26, 1}, []byte{0, 0, 1, 0x02, 1}},
		codecAV1:  {[]byte{0x0a, 2, 0, 0, 0x32, 2, 0, 0}, []byte{0x32, 2, 0x20, 0}},
	} {
		t.Run(codec, func(t *testing.T) {
			requests := 0
			ps := new(peerSession)
			w := &wsSampleWriter{
				ctx: context.Background(), ch: make(chan relayFrame, 2), frameType: 1, startTime: time.Now(),
				keys: &ps.keysGenerated, standby: &ps.standby, refresh: func() { requests++ },
			}
			w.SetActiveCodecName(codec)
			var sent atomic.Bool
			push := func(data []byte) {
				t.Helper()
				if err := w.writeTracked(media.Sample{Data: data}, &sent); err != nil {
					t.Fatal(err)
				}
			}
			push(frames.key)
			push(frames.delta)
			push(frames.delta)
			push(frames.delta)
			if sent.Load() || len(w.ch) != 0 || requests != 1 || w.queued.Load() != 0 {
				t.Fatal("dropped chain did not pause or spammed key requests")
			}
			push(frames.key)
			push(frames.delta)
			if len(w.ch) != 2 {
				t.Fatal("failed to resume")
			}
			if got := ps.videoTotals(); got != (videoTotals{}) {
				t.Fatalf("counted queued or dropped video: %+v", got)
			}
			for _, want := range [][]byte{frames.key, frames.delta} {
				frame := <-w.ch
				if !w.takeVideo(frame, frame.at) || !bytes.Equal(frame.data[6:], want) {
					t.Fatal("recovery order failed")
				}
				frame.sent(ps)
			}
			relayFrame{data: []byte{2, 0, 0, 0, 0, 0, 0, 0}}.sent(ps)
			if got := ps.videoTotals(); got.frames != 2 || got.payloadBytes != uint64(len(frames.key)+len(frames.delta)) {
				t.Fatalf("expected video payload only, got %+v", got)
			}
			if !sent.Load() || w.queued.Load() != 0 {
				t.Fatal("missing confirmation or leaked bytes")
			}
		})
	}
}

func TestWSAudioDiscardsOldest(t *testing.T) {
	w := &wsSampleWriter{ctx: context.Background(), ch: make(chan relayFrame, 2), frameType: 2}
	for i := byte(1); i <= 3; i++ {
		_ = w.WriteSample(media.Sample{Data: []byte{i}})
	}
	if len(w.ch) != 2 || (<-w.ch).data[1] != 2 || (<-w.ch).data[1] != 3 {
		t.Fatal("old audio queued ahead of current samples")
	}
}
