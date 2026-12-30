package viewer

import (
	"testing"
	"time"
)

func TestVideoWatch(t *testing.T) {
	var w videoWatch
	start := time.Now()
	at := func(n int) time.Time { return start.Add(time.Duration(n) * time.Second) }
	w.start(start)
	for _, step := range [][2]int{{2, 0}, {3, 1}, {4, 0}, {6, 2}, {10, 3}, {11, 0}} {
		if got := w.next(at(step[0])); got != step[1] {
			t.Fatalf("step %v got %v", step, got)
		}
	}
	if !w.show(at(12)) || w.show(at(13)) {
		t.Fatal("incorrect presentation transition")
	}
	w.demandOnly = true
	if w.next(at(60)) != 0 {
		t.Fatal("static desktop triggered reconnect")
	}
	w.packet(at(60))
	w.packet(at(62))
	if w.next(at(63)) != 1 {
		t.Fatal("packets concealed stalled decoder")
	}
	w.reset()
	if w.next(at(90)) != 0 {
		t.Fatal("old timer leaked")
	}
}

func TestVideoPresentationStaysWithDecoderOwner(t *testing.T) {
	confirmed := 0
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	direct := NewSession(Config{}, Callbacks{OnVideoPresented: func() { confirmed++ }})
	direct.gotFirstFrame.Store(true)
	old := root.attempt.Load()
	root.handover.active.Store(direct)
	root.routed().presentedFor(old)
	if confirmed != 0 || direct.attempt.Load().watch.presented {
		t.Fatal("a delayed relay sample confirmed an unrendered direct picture")
	}
	root.routed().presentedFor(direct.attempt.Load())
	if confirmed != 1 {
		t.Fatal("direct picture did not confirm the new route")
	}
}

func TestScreenCaptureKitIdleRefreshDoesNotCountAsFreeze(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.handleControlText([]byte(`{"type":"stream.state","pipeline":"ScreenCaptureKit + VideoToolbox HEVC"}`))
	w := &s.attempt.Load().watch
	now := time.Unix(1000, 0)
	w.show(now)
	for range 5 {
		now = now.Add(time.Second + 10*time.Millisecond)
		if got := w.freezeDuration(now); got != 0 {
			t.Fatalf("idle interval reported as a running freeze: %v", got)
		}
		w.packet(now)
		w.show(now)
	}
	if w.freezes != 0 || w.frozen != 0 {
		t.Fatalf("idle refresh counted as %d freezes over %v", w.freezes, w.frozen)
	}
	// Even a single late decode after the idle refresh is a real stall.
	now = now.Add(time.Second)
	w.packet(now)
	w.packet(now.Add(200 * time.Millisecond))
	now = now.Add(350 * time.Millisecond)
	w.show(now)
	if w.freezes != 1 || w.frozen != 350*time.Millisecond {
		t.Fatalf("lost decoder stall: count=%d duration=%v", w.freezes, w.frozen)
	}
	// A missing refresh must still trigger the regular recovery schedule.
	if got := w.freezeDuration(now.Add(1500 * time.Millisecond)); got != 500*time.Millisecond {
		t.Fatalf("missing idle refresh reported a gap of %v", got)
	}
	for stage, seconds := range []int{3, 6, 10} {
		if got := w.next(now.Add(time.Duration(seconds) * time.Second)); got != stage+1 {
			t.Fatalf("recovery at %ds got stage %d", seconds, got)
		}
	}
	s.handleControlText([]byte(`{"type":"stream.state","pipeline":"x11grab"}`))
	if got := w.freezeDuration(now.Add(300 * time.Millisecond)); got != 300*time.Millisecond {
		t.Fatalf("idle allowance leaked to a different pipeline: %v", got)
	}
}

func TestVideoWatchDecodePresentLatency(t *testing.T) {
	var w videoWatch
	base := time.Unix(2000, 0)
	for i := 1; i <= 10; i++ {
		w.packet(base)
		w.show(base.Add(time.Duration(i*10) * time.Millisecond))
		base = base.Add(200 * time.Millisecond)
	}
	freezes, _, dec := w.stats(base)
	if freezes != 0 {
		t.Fatalf("unexpected freezes=%d", freezes)
	}
	if dec.Count != 10 || dec.P50Ms != 50 || dec.P95Ms != 100 || dec.P99Ms != 100 {
		t.Fatalf("unexpected decodePresent stats: %+v", dec)
	}
	w.reset()
	_, _, dec = w.stats(base)
	if dec.Count != 0 {
		t.Fatalf("expected reset decodePresent count=0, got %+v", dec)
	}
}

func TestWindowsQUICWatchdogAwaitsCaptureModeAndStillRecoversPendingVideo(t *testing.T) {
	start := time.Unix(2000, 0)
	w := videoWatch{windowsQUIC: true}
	w.show(start)
	if w.next(start.Add(3*time.Second)) != 1 || w.next(start.Add(6*time.Second)) != 0 ||
		w.next(start.Add(10*time.Second)) != 2 || w.next(start.Add(15*time.Second)) != 3 {
		t.Fatal("unknown mode must allow a snapshot without suppressing recovery indefinitely")
	}
	w.show(start)
	w.mu.Lock()
	w.captureModeKnown, w.demandOnly = true, true
	w.mu.Unlock()
	afterIdle := start.Add(time.Minute)
	if w.next(afterIdle) != 0 {
		t.Fatal("a static demand-driven desktop must not reconnect")
	}
	w.packet(afterIdle)
	if w.next(afterIdle.Add(time.Second)) != 1 || w.next(afterIdle.Add(6*time.Second)) != 2 ||
		w.next(afterIdle.Add(10*time.Second)) != 3 {
		t.Fatal("demand-driven capture must still recover a real presentation stall")
	}
}

func TestWindowsQUICWatchdogUsesFreshEncoderReportsWhenVideoStops(t *testing.T) {
	start := time.Unix(2000, 0)
	w := videoWatch{windowsQUIC: true, demandOnly: true, captureModeKnown: true}
	w.show(start)
	// An in-flight or stale report must not cut a quiet desktop off.
	w.hostEncoded(start.Add(time.Second))
	idle := start.Add(time.Minute)
	if got := w.next(idle); got != 0 {
		t.Fatalf("idle desktop: unexpected action %d", got)
	}
	for second := 0; second <= 11; second++ {
		now := idle.Add(time.Duration(second) * time.Second)
		w.hostEncoded(now)
		want := 0
		switch second {
		case 3:
			want = 1
		case 10:
			want = reconnectHostVideoSilent
		}
		if got := w.next(now); got != want {
			t.Fatalf("after %ds of encoder output without video: action %d, want %d", second, got, want)
		}
	}
	w.packet(idle.Add(12 * time.Second))
	w.show(idle.Add(12 * time.Second))
	if got := w.next(idle.Add(time.Minute)); got != 0 {
		t.Fatalf("fresh frame followed by idle: unexpected action %d", got)
	}
}
