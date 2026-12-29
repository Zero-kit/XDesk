package capture

import (
	"context"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

func gpuTestReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatal("missing encoder event")
		var zero T
		return zero
	}
}

type gpuTestOutput chan byte

func (ch gpuTestOutput) WriteSample(s media.Sample) error {
	ch <- s.Data[len(s.Data)-1]
	return nil
}

func TestGPUProfileSplitAndRejoin(t *testing.T) {
	var pool Pool
	type encoder struct {
		ctx    context.Context
		writer SampleWriter
		kbps   int
	}
	started := make(chan encoder, 4)
	run := func(ctx context.Context, w SampleWriter, fps, kbps int) error {
		started <- encoder{ctx, w, kbps}
		Notify(ctx, State{FPS: fps, Bitrate: kbps})
		<-ctx.Done()
		return ctx.Err()
	}
	type peer struct {
		states chan int
		rates  chan int
		frames gpuTestOutput
	}
	subscribe := func() peer {
		p := peer{make(chan int, 8), make(chan int, 1), make(gpuTestOutput, 8)}
		ctx, cancel := context.WithCancel(context.Background())
		ctx = context.WithValue(ctx, captureControlKey{}, Options{Display: 1, Bitrate: p.rates})
		ctx = context.WithValue(ctx, captureCallbackKey{}, func(s State) { p.states <- s.Bitrate })
		done := make(chan error, 1)
		go func() { done <- pool.Stream(ctx, p.frames, 60, 8000, run) }()
		t.Cleanup(func() { cancel(); gpuTestReceive(t, done) })
		if rate := gpuTestReceive(t, p.states); rate != 8000 {
			t.Fatal(rate)
		}
		return p
	}
	first := subscribe()
	shared := gpuTestReceive(t, started)
	second := subscribe()
	second.rates <- 3000
	low := gpuTestReceive(t, started)
	if low.kbps != 3000 || gpuTestReceive(t, second.states) != 3000 || len(OptionsFrom(shared.ctx).Bitrate) != 0 {
		t.Fatal("one peer's update affected the other peer")
	}
	frame := func(tag byte) media.Sample {
		return media.Sample{Data: []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, tag}}
	}
	_ = shared.writer.WriteSample(frame(1))
	_ = low.writer.WriteSample(media.Sample{Data: []byte{0, 0, 1, 0x41, 2}})
	_ = low.writer.WriteSample(frame(3))
	if gpuTestReceive(t, first.frames) != 1 || gpuTestReceive(t, second.frames) != 3 {
		t.Fatal("subscriber did not start on its own complete keyframe")
	}
	second.rates <- 8000
	if gpuTestReceive(t, second.states) != 8000 || low.ctx.Err() == nil || shared.ctx.Err() != nil || len(started) != 0 {
		t.Fatal("returning peer did not reuse the existing profile")
	}
	_ = shared.writer.WriteSample(frame(4))
	if gpuTestReceive(t, first.frames) != 4 || gpuTestReceive(t, second.frames) != 4 {
		t.Fatal("failed to receive shared keyframe")
	}
}

func TestGPURejectedAndSupersededUpdates(t *testing.T) {
	var pool Pool
	key := gpuProfile{display: 1, fps: 60, kbps: 8000}
	sub := &gpuSubscriber{states: make(chan State, 1), ceiling: func() int { return 6000 }}
	started := make(chan context.Context, 1)
	g := pool.join(key, sub, func(ctx context.Context, _ SampleWriter, _, _ int) error {
		started <- ctx
		<-ctx.Done()
		return ctx.Err()
	})
	defer g.leave(sub)
	ctx := gpuTestReceive(t, started)
	if mustReconfigureMFT(ctx, 6000, 4000) || !mustReconfigureMFT(ctx, 8000, 6000) || mustReconfigureMFT(ctx, 8000, 7000) {
		t.Fatal("reconfigure only to honor a reduced hard cap")
	}
	g.retune(5000)
	g.retune(4000)
	g.announce(State{FPS: 60, Bitrate: 8000})
	if len(sub.states) != 0 || gpuTestReceive(t, OptionsFrom(ctx).Bitrate) != 4000 {
		t.Fatal("stale profile replaced a queued update")
	}
	g.announce(State{FPS: 60, Bitrate: 4000})
	if gpuTestReceive(t, sub.states).Bitrate != 4000 || pool.groups[key] != nil {
		t.Fatal("accepted bitrate not indexed")
	}
	g.retune(3000)
	gpuTestReceive(t, OptionsFrom(ctx).Bitrate)
	g.announce(State{FPS: 60, Bitrate: 4000})
	key.kbps = 4000
	if gpuTestReceive(t, sub.states).Bitrate != 4000 || pool.groups[key] != g || len(pool.groups) != 1 {
		t.Fatal("driver rejection advertised the unaccepted target")
	}
	g.retune(12000)
	gpuTestReceive(t, OptionsFrom(ctx).Bitrate)
	g.announce(State{FPS: 60, Bitrate: 4000, TargetKbps: 12000})
	if gpuTestReceive(t, sub.states).Bitrate != 4000 || pool.groups[key] != nil {
		t.Fatal("pending resize was advertised as applied or joined the old pool profile")
	}
	if !g.retune(4000) || gpuTestReceive(t, OptionsFrom(ctx).Bitrate) != 4000 {
		t.Fatal("stale resize survived the return to the original rate")
	}
}

func TestMFTOutputQueueRecovery(t *testing.T) {
	q := encoderOutputQueue[[]byte]{frames: make(chan []byte, 2), meter: &Counters{}}
	now := time.Unix(5, 0)
	q.push([]byte{1}, true)
	q.push([]byte{2}, false)
	if q.requestKeyframe(now) {
		t.Fatal("intact queue requested recovery")
	}
	q.push([]byte{3}, false)
	if !q.requestKeyframe(now) || q.requestKeyframe(now.Add(200*time.Millisecond)) || !q.requestKeyframe(now.Add(300*time.Millisecond)) {
		t.Fatal("missing or unbounded keyframe requests")
	}
	if (<-q.frames)[0] != 1 {
		t.Fatal("lost first intact frame")
	}
	q.push([]byte{4}, false)
	if q.meter.overflows.Load() != 1 {
		t.Fatal("one MFT chain break should count once until the IDR")
	}
	if len(q.frames) != 1 {
		t.Fatal("broken delta escaped before recovery")
	}
	q.push([]byte{5}, true)
	q.push([]byte{6}, false)
	if q.requestKeyframe(now.Add(time.Second)) || len(q.frames) != 2 || (<-q.frames)[0] != 5 || (<-q.frames)[0] != 6 {
		t.Fatal("new random access frame did not replace the old prefix")
	}
}

func TestGPUFullSubscriberAcceptsRecovery(t *testing.T) {
	sub := &gpuSubscriber{meter: &Counters{}, frames: make(chan gpuSample, 1)}
	g := &gpuGroup{pool: &Pool{}, members: map[*gpuSubscriber]bool{sub: true}, refresh: make(chan struct{}, 1)}
	delta := media.Sample{Data: []byte{0, 0, 1, 0x41, 1}}
	_ = g.WriteSample(delta)
	_ = g.WriteSample(delta)
	if !sub.waiting || len(g.refresh) != 1 {
		t.Fatal("did not request an IDR on overflow")
	}
	_ = g.WriteSample(media.Sample{Data: []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 2}})
	if sub.waiting || !decoderReady(gpuTestReceive(t, sub.frames).sample.Data, false) {
		t.Fatal("full subscriber discarded its recovery frame")
	}
}

func TestGPUSecondGapRetriesAfterThrottle(t *testing.T) {
	sub := &gpuSubscriber{meter: &Counters{}, frames: make(chan gpuSample, 1)}
	g := &gpuGroup{pool: &Pool{}, members: map[*gpuSubscriber]bool{sub: true}, refresh: make(chan struct{}, 1)}
	delta := media.Sample{Data: []byte{0, 0, 1, 0x41, 1}}
	key := media.Sample{Data: []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 2}}
	_ = g.WriteSample(delta)
	_ = g.WriteSample(delta)
	gpuTestReceive(t, g.refresh)
	_ = g.WriteSample(key)
	// Another overflow inside the previous request's throttle window.
	// Pin that window until it is explicitly released below.
	g.lastRequest = time.Now().Add(time.Minute)
	_ = g.WriteSample(delta)
	_ = g.WriteSample(delta)
	if !sub.waiting || len(g.refresh) != 0 || !sub.retryAt.IsZero() {
		t.Fatal("a throttled request inherited the old gap's retry deadline")
	}
	if !decoderReady(gpuTestReceive(t, sub.frames).sample.Data, false) {
		t.Fatal("intact keyframe was discarded while waiting")
	}
	g.lastRequest = time.Now().Add(-gpuRefreshInterval)
	_ = g.WriteSample(delta)
	if len(g.refresh) != 1 || sub.retryAt != g.lastRequest.Add(gpuRefreshRetry) {
		t.Fatal("missing recovery request when the throttle expired")
	}
	gpuTestReceive(t, g.refresh)
	g.lastRequest = time.Now().Add(-gpuRefreshInterval)
	_ = g.WriteSample(delta)
	if len(g.refresh) != 0 || len(sub.frames) != 0 {
		t.Fatal("a broken chain retried early or leaked a delta")
	}
}

func TestGPUThrottledJoinCoalescesWaiters(t *testing.T) {
	key := gpuProfile{display: 1, fps: 120, kbps: 8000, hevc: true}
	healthy := &gpuSubscriber{meter: &Counters{}, frames: make(chan gpuSample, 3)}
	pool := &Pool{}
	g := &gpuGroup{pool: pool, key: key, members: map[*gpuSubscriber]bool{healthy: true},
		refresh: make(chan struct{}, 1), lastRequest: time.Now().Add(time.Minute)}
	pool.groups = map[gpuProfile]*gpuGroup{key: g}
	g.hevc.Store(true)
	join := func() *gpuSubscriber {
		sub := &gpuSubscriber{meter: &Counters{}, frames: make(chan gpuSample, 1)}
		pool.join(key, sub, nil)
		return sub
	}
	first, second := join(), join()
	delta := media.Sample{Data: []byte{0, 0, 1, 0x02, 0x01, 0x80}}
	_ = g.WriteSample(delta)
	if len(g.refresh) != 0 || !first.retryAt.IsZero() || !second.retryAt.IsZero() {
		t.Fatal("joining during throttle started a two-second backoff")
	}
	g.lastRequest = time.Now().Add(-gpuRefreshInterval)
	_ = g.WriteSample(delta)
	if len(g.refresh) != 1 || first.retryAt != g.lastRequest.Add(gpuRefreshRetry) || first.retryAt != second.retryAt {
		t.Fatal("waiting subscribers did not share a single accepted recovery request")
	}
	if healthy.waiting || !healthy.retryAt.IsZero() || len(healthy.frames) != 2 || len(first.frames)+len(second.frames) != 0 {
		t.Fatal("recovery interfered with a live stream or forwarded a broken chain")
	}
}

func TestGPUBacklogIsLocalToSlowSubscriber(t *testing.T) {
	makeSubscriber := func() *gpuSubscriber {

		return &gpuSubscriber{meter: NewCounters(true), frames: make(chan gpuSample, 1)}
	}
	slow, fast := makeSubscriber(), makeSubscriber()
	g := &gpuGroup{pool: &Pool{}, members: map[*gpuSubscriber]bool{slow: true, fast: true}, refresh: make(chan struct{}, 1)}
	delta := media.Sample{Data: []byte{0, 0, 1, 0x41, 1}}
	key := media.Sample{Data: []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 2}}
	g.meter.overflows.Store(3)
	for _, sample := range []media.Sample{key, delta, delta, key, delta, delta} {
		_ = g.WriteSample(sample)
		gpuTestReceive(t, fast.frames)
	}
	if got := slow.meter.overflows.Load(); got != 2 {
		t.Fatalf("two broken reference chains counted as %d", got)
	}
	if len(slow.meter.overflowAt) != 2 {
		t.Fatal("missing private QUIC pressure events")
	}
	if fast.waiting || fast.meter.overflows.Load() != 0 || len(fast.meter.overflowAt) != 0 {
		t.Fatal("slow subscriber transferred congestion to healthy peer")
	}
}

func TestGPUFullSubscriberKeepsIncomingIDR(t *testing.T) {
	sub := &gpuSubscriber{meter: &Counters{}, frames: make(chan gpuSample, 1)}
	g := &gpuGroup{pool: &Pool{}, members: map[*gpuSubscriber]bool{sub: true}, refresh: make(chan struct{}, 1)}
	_ = g.WriteSample(media.Sample{Data: []byte{0, 0, 1, 0x41, 1}})
	_ = g.WriteSample(media.Sample{Data: []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 2}})
	if sub.waiting || len(g.refresh) != 0 || !decoderReady(gpuTestReceive(t, sub.frames).sample.Data, false) {
		t.Fatal("full subscriber asked for a replacement instead of retaining the incoming IDR")
	}
}

func TestGPUSharingAndIsolation(t *testing.T) {
	var pool Pool
	makeSub := func() *gpuSubscriber {
		return &gpuSubscriber{meter: &Counters{}, frames: make(chan gpuSample, 1), states: make(chan State, 1)}
	}
	run := func(ctx context.Context, _ SampleWriter, _, _ int) error { <-ctx.Done(); return ctx.Err() }
	key := gpuProfile{display: 1, fps: 60, kbps: 5000}
	a, b := makeSub(), makeSub()
	g := pool.join(key, a, run)
	if pool.join(key, b, run) != g {
		t.Fatal("capture not shared")
	}
	for _, other := range []gpuProfile{
		{display: 2, fps: 60, kbps: 5000}, {display: 1, fps: 30, kbps: 5000},
		{display: 1, fps: 60, kbps: 8000}, {display: 1, fps: 60, kbps: 5000, hevc: true},
		{display: 1, fps: 60, kbps: 5000, hevc: true, hdr10: true},
		{display: 1, fps: 60, kbps: 5000, encoder: "nvenc"},
	} {
		c := makeSub()
		separate := pool.join(other, c, run)
		if separate == g {
			t.Fatal("different profiles shared", other)
		}
		separate.leave(c)
	}
	keyframe := media.Sample{Data: []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 1}}
	delta := media.Sample{Data: []byte{0, 0, 1, 0x41, 1}}
	_ = g.WriteSample(delta)
	if len(a.frames)+len(b.frames) != 0 {
		t.Fatal("started from delta")
	}
	_ = g.WriteSample(keyframe)
	if len(a.frames) != 1 || len(b.frames) != 1 {
		t.Fatal("missing IDR")
	}
	<-a.frames
	_ = g.WriteSample(delta)
	<-b.frames
	if len(a.frames) != 1 || !b.waiting {
		t.Fatal("slow peer affected healthy peer")
	}
	_ = g.WriteSample(delta)
	if len(b.frames) != 0 {
		t.Fatal("sent broken delta chain")
	}
	g.leave(a)
	select {
	case <-g.done:
		t.Fatal("first disconnect stopped encoder")
	default:
	}
	_ = g.WriteSample(keyframe)
	if len(b.frames) != 1 {
		t.Fatal("recovery failed")
	}
	g.leave(b)
	select {
	case <-g.done:
	case <-time.After(time.Second):
		t.Fatal("encoder leaked")
	}
	if len(pool.groups) != 0 {
		t.Fatal("pool leak")
	}
}
