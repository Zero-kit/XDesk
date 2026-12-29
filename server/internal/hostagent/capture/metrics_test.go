package capture

import (
	"testing"
	"time"
)

func TestNativeGOPConfig(t *testing.T) {
	oldBaseline := BaselineRecovery
	defer func() { BaselineRecovery = oldBaseline }()

	t.Setenv("XDESK_GOP_SECONDS", "")
	BaselineRecovery = false
	if got := nativeGOPSeconds(1); got != 10 {
		t.Fatalf("default GOP seconds = %d, want 10", got)
	}
	if got := nativeGOPFrames(60, 1); got != 600 {
		t.Fatalf("default 60fps GOP frames = %d, want 600", got)
	}

	BaselineRecovery = true
	if got := nativeGOPSeconds(2); got != 2 {
		t.Fatalf("baseline GOP seconds = %d, want 2", got)
	}

	BaselineRecovery = false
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
	c := &Counters{}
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
	var nilCounters *Counters
	nilCounters.recordEncode(time.Millisecond)
	nilCounters.recordEncodeMicros(1000)
	nilCounters.recordQueue(time.Millisecond)
	nilCounters.recordSend(time.Millisecond)
	nilCounters.recordKeyframe(1024)
}

func TestEncoderOverflowRequestsIDR(t *testing.T) {
	// Overflow sets waitKey and triggers immediate encoder refresh.
	c := &Counters{}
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
