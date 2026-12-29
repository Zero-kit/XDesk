package hostagent

import (
	"context"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/adaptation"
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
		rootCtx: context.Background(), abr: adaptation.New(12000),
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
		c := newCaptureCounters(&peerSession{videoTrack: track, abr: adaptation.New(12000)})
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
		rootCtx: ctx, abr: adaptation.New(12000),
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

func TestNativeGOPConfig(t *testing.T) {
	oldBaseline := baselineRecovery
	defer func() { baselineRecovery = oldBaseline }()

	t.Setenv("XDESK_GOP_SECONDS", "")
	baselineRecovery = false
	if got := nativeGOPSeconds(1); got != 10 {
		t.Fatalf("default GOP seconds = %d, want 10", got)
	}
	if got := nativeGOPFrames(60, 1); got != 600 {
		t.Fatalf("default 60fps GOP frames = %d, want 600", got)
	}

	baselineRecovery = true
	if got := nativeGOPSeconds(2); got != 2 {
		t.Fatalf("baseline GOP seconds = %d, want 2", got)
	}

	baselineRecovery = false
	t.Setenv("XDESK_GOP_SECONDS", "15")
	if got := nativeGOPFrames(30, 1); got != 450 {
		t.Fatalf("env override GOP frames = %d, want 450", got)
	}

	for _, bad := range []string{"0", "61", "-5", "abc"} {
		t.Setenv("XDESK_GOP_SECONDS", bad)
		if got := nativeGOPSeconds(1); got != 10 {
			t.Fatalf("invalid env %q returned %d, want default 10", bad, got)
		}
	}
}

func TestCaptureCountersStageLatenciesAndKeyframes(t *testing.T) {
	c := &captureCounters{}
	for i := 1; i <= 10; i++ {
		c.recordEncode(time.Duration(i) * time.Millisecond)
		c.recordQueue(time.Duration(i*500) * time.Microsecond)
		c.recordSend(time.Duration(i*2) * time.Millisecond)
	}
	c.recordKeyframe(100 * 1024)
	c.recordKeyframe(300 * 1024)

	if s := c.encodeLatency.Snapshot(); s.Count != 10 || s.P50Ms != 5 || s.P95Ms != 10 {
		t.Fatalf("encode latency = %+v", s)
	}
	if s := c.queueLatency.Snapshot(); s.Count != 10 || s.P50Ms != 2.5 || s.P95Ms != 5 {
		t.Fatalf("queue latency = %+v", s)
	}
	if s := c.sendLatency.Snapshot(); s.Count != 10 || s.P50Ms != 10 || s.P95Ms != 20 {
		t.Fatalf("send latency = %+v", s)
	}
	if got := c.keyframes.Load(); got != 2 {
		t.Fatalf("keyframes = %d, want 2", got)
	}
	if got := c.keyframeBytes.Load(); got != 400*1024 {
		t.Fatalf("keyframeBytes = %d, want %d", got, 400*1024)
	}
	if got := c.keyframeMaxBytes.Load(); got != 300*1024 {
		t.Fatalf("keyframeMaxBytes = %d, want %d", got, 300*1024)
	}

	// Nil receiver safety.
	var nilCounters *captureCounters
	nilCounters.recordEncode(time.Millisecond)
	nilCounters.recordEncodeMicros(1000)
	nilCounters.recordQueue(time.Millisecond)
	nilCounters.recordSend(time.Millisecond)
	nilCounters.recordKeyframe(1024)
}

func TestOnDemandIDRRequestPath(t *testing.T) {
	ps := &peerSession{keyframes: make(chan struct{}, 1)}
	ps.requestKeyframe()
	select {
	case <-ps.keyframes:
	default:
		t.Fatal("initial keyframe request was dropped")
	}
	// Cooldown suppresses an immediate duplicate.
	ps.requestKeyframe()
	select {
	case <-ps.keyframes:
		t.Fatal("duplicate request bypassed 300ms cooldown")
	default:
	}

	// Overflow sets waitKey and triggers immediate encoder refresh.
	c := &captureCounters{}
	q := newEncoderOutputQueue[int](c)
	q.push(1, true)
	for range 5 {
		q.push(2, false)
	}
	now := time.Now()
	if !q.requestKeyframe(now) {
		t.Fatal("overflow did not trigger immediate IDR request")
	}
	if q.requestKeyframe(now.Add(100 * time.Millisecond)) {
		t.Fatal("queue IDR request bypassed 300ms retry throttle")
	}
	if !q.requestKeyframe(now.Add(300 * time.Millisecond)) {
		t.Fatal("queue IDR request did not retry after cooldown")
	}
}

func TestDesktopSettleTracker(t *testing.T) {
	var settle desktopSettleTracker
	t0 := time.Unix(100, 0)

	// Motion frame is immediately due.
	if !settle.due(time.Time{}, t0, true, false) {
		t.Fatal("motion frame should be due")
	}
	lastSent := t0

	// 200ms idle: before settle delay, not due.
	if settle.due(lastSent, t0.Add(200*time.Millisecond), false, false) {
		t.Fatal("200ms idle should not trigger settle frame")
	}

	// 350ms idle: emits a single settle quality-refinement frame.
	tSettle := t0.Add(350 * time.Millisecond)
	if !settle.due(lastSent, tSettle, false, false) {
		t.Fatal("350ms idle after motion should trigger settle frame")
	}
	lastSent = tSettle

	// 700ms idle (350ms after settle): settle already fired, should not re-fire.
	if settle.due(lastSent, t0.Add(700*time.Millisecond), false, false) {
		t.Fatal("700ms idle should not trigger a second settle frame")
	}
	// 700ms after settle: still before 1s idle keepalive.
	if settle.due(lastSent, tSettle.Add(700*time.Millisecond), false, false) {
		t.Fatal("700ms after settle should not trigger 1s keepalive")
	}

	// 1000ms after settle: normal 1s idle keepalive.
	if !settle.due(lastSent, tSettle.Add(time.Second), false, false) {
		t.Fatal("1000ms after settle should trigger normal idle keepalive")
	}
}
