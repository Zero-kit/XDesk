package hostagent

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/stream"

	"xdesk/server/internal/hostagent/adaptation"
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
				keys: &ps.keysGenerated, standby: &ps.standby, refresh: func(r stream.RelayRefresh) {
					if r == stream.RelayCongested {
						requests++
					}
				},
			}
			w.SetActiveCodecName(codec)
			var sent atomic.Bool
			push := func(data []byte) {
				t.Helper()
				if err := w.WriteTracked(media.Sample{Data: data}, &sent); err != nil {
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

func TestWSRelayBackpressureAdjustsEncoderInPlace(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{
		rootCtx: context.Background(), relayCtrlCh: make(chan []byte, 4),
		targetFPS: 120, targetBitrateKbps: 12000,
		abr: adaptation.New(12000), keyframes: make(chan struct{}, 1), bitrateCh: make(chan int, 1),
		applied: capture.State{FPS: 120, Bitrate: 12000, Pipeline: "ScreenCaptureKit + VideoToolbox HEVC"},
	}
	a.handleControlPacket(ps, []byte(`{"type":"keyframe.req"}`))
	if ps.abr.Current() != 12000 || len(ps.keyframes) != 1 {
		t.Fatal("ordinary keyframe request changed the bitrate")
	}
	congested := []byte(`{"type":"keyframe.req","relay_congested":true}`)
	a.handleControlPacket(ps, congested)
	a.handleControlPacket(ps, congested)
	if ps.abr.Current() != 9000 || len(ps.bitrateCh) != 1 || <-ps.bitrateCh != 9000 || ps.targetFPS != 120 || ps.applied.FPS != 120 {
		t.Fatalf("queue pressure did not update the live encoder once: %+v", ps.applied)
	}
	ps.abr.SetEnabled(false)
	a.handleControlPacket(ps, congested)
	if ps.abr.Current() != 12000 || len(ps.bitrateCh) != 0 {
		t.Fatal("disabled ABR changed bitrate")
	}
}

func TestWSWaitingSkipsFrameCopy(t *testing.T) {
	w := &wsSampleWriter{ctx: t.Context(), ch: make(chan relayFrame, 1), frameType: 1, startTime: time.Now()}
	delta := media.Sample{Data: append([]byte{0, 0, 1, 0x41, 1}, make([]byte, 128<<10)...)}
	w.WriteSample(delta)
	w.WriteSample(delta)
	if n := testing.AllocsPerRun(100, func() { w.WriteSample(delta) }); n != 0 {
		t.Fatalf("waiting for IDR allocated %v times per unusable frame", n)
	}
}
