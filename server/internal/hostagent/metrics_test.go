package hostagent

import (
	"context"
	"testing"
	"time"
)

func TestVideoSendRates(t *testing.T) {
	prev := videoTotals{frames: 10, payloadBytes: 1000}
	next := videoTotals{frames: 85, payloadBytes: 157250}
	// A late tick should still report decimal kbps over the elapsed interval.
	if got := next.rates(prev, 1.25); got["type"] != "stream.metrics" || got["send_fps"] != 60.0 || got["video_send_kbps"] != 1000.0 {
		t.Fatalf("busy sample: %v", got)
	}
	if got := next.rates(next, 1); got["send_fps"] != 0.0 || got["video_send_kbps"] != 0.0 {
		t.Fatalf("idle sample: %v", got)
	}
}

func TestQUICEncoderBacklogUsesExistingABR(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{
		rootCtx: context.Background(), abr: newHostABR(12000),
		videoTrack: &quicSampleWriter{}, bitrateCh: make(chan int, 1),
		applied: captureState{FPS: 120, Bitrate: 12000, Pipeline: "ScreenCaptureKit + VideoToolbox HEVC"},
	}
	c := newCaptureCounters(ps)
	t0 := time.Unix(10, 0)
	ps.probing.Store(true)
	a.observeEncoderBacklog(ps, c, t0)
	ps.probing.Store(false)
	a.observeEncoderBacklog(ps, c, t0.Add(900*time.Millisecond))
	if ps.abr.Current() != 12000 {
		t.Fatal("a probe or one scheduling hiccup reduced quality")
	}
	a.observeEncoderBacklog(ps, c, t0.Add(1100*time.Millisecond))
	if ps.abr.Current() != 9000 {
		t.Fatal("losses 200 ms apart across the reporting boundary were ignored")
	}
	a.observeEncoderBacklog(ps, c, t0.Add(1500*time.Millisecond))
	if ps.abr.Current() != 9000 || len(ps.bitrateCh) != 1 || <-ps.bitrateCh != 9000 || ps.applied.FPS != 120 {
		t.Fatal("encoder overflow did not respect ABR cooldown and FPS")
	}
	a.observeEncoderBacklog(ps, c, t0.Add(3*time.Second))
	if ps.abr.Current() != 9000 {
		t.Fatal("isolated later overflow combined with expired feedback")
	}
	ps.standby.Store(true)
	a.observeEncoderBacklog(ps, c, t0.Add(3400*time.Millisecond))
	ps.standby.Store(false)
	a.observeEncoderBacklog(ps, c, t0.Add(3600*time.Millisecond))
	if ps.abr.Current() != 9000 {
		t.Fatal("standby carried pressure into resumed stream")
	}
}

func TestEncoderBacklogDoesNotBlockProducer(t *testing.T) {
	for _, track := range []SampleWriter{&quicSampleWriter{}, &rtcWriter{}, &wsSampleWriter{}} {
		c := newCaptureCounters(&peerSession{videoTrack: track, abr: newHostABR(12000)})
		q := newEncoderOutputQueue[int](c)
		for range 5 {
			q.push(1, true)
			for range 8 {
				q.push(2, false)
			}
		}
		if got := c.overflows.Load(); got != 5 {
			t.Fatalf("%T lost %d chains, want 5", track, got)
		}
		if _, direct := track.(*quicSampleWriter); direct {
			if len(c.overflowAt) != 2 {
				t.Fatal("missing bounded QUIC congestion notifications")
			}
		} else if c.overflowAt != nil {
			t.Fatalf("%T has duplicate congestion feedback", track)
		}
	}
}

func TestEncoderBacklogRetunesDirectMFTBeforeStatsTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ps := &peerSession{
		rootCtx: ctx, abr: newHostABR(12000),
		videoTrack: &quicSampleWriter{}, bitrateCh: make(chan int, 1),
		applied: captureState{FPS: 120, Bitrate: 12000, Pipeline: "DXGI + D3D11 + Hardware MFT H.264"},
	}
	c := newCaptureCounters(ps)
	q := newEncoderOutputQueue[int](c)
	for range 2 {
		q.push(0, true)
		for range 4 {
			q.push(1, false)
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); new(Agent).reportRates(ctx, ps, c) }()
	select {
	case next := <-ps.bitrateCh:
		if next != 9000 {
			t.Fatalf("got %d kbps", next)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatal("sustained QUIC overflow waited for the next statistics tick")
	}
	cancel()
	<-done
}
