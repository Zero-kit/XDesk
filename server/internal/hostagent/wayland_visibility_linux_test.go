package hostagent

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/stream"
)

func TestWaylandVisibilityLegacy(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	p := &waylandPortal{ctx: ctx}
	ps := &peerSession{targetFPS: 120, capDone: make(chan struct{})}
	input := &portalInput{}
	p.bindVisibility(ps, input, 90)
	ps.portal.Store(input)
	a := new(Agent)
	hide := func() { a.handleControlPacket(ps, []byte(`{"type":"stream.visibility","hidden":true}`)) }
	show := func() { a.handleControlPacket(ps, []byte(`{"type":"stream.visibility","hidden":false}`)) }
	hide()
	show()
	hide()
	started := make(chan int, 1)
	done := make(chan error, 1)
	go func() {
		done <- p.visibility.runAtVisibleFPS(ctx, 90, func(ctx context.Context, fps int) error {
			started <- fps
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	expect := func(want int) {
		t.Helper()
		select {
		case got := <-started:
			if want != got {
				t.Fatalf("got %d, want %d", got, want)
			}
		case <-ctx.Done():
			t.Fatal("legacy worker stalled")
		}
	}
	expect(1)
	show()
	expect(90)
	hide()
	expect(1)
	show()
	expect(90)
	ps.capDone = make(chan struct{})
	if input.setFPS(1) {
		t.Fatal("old generation accepted an update")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker ignored cancellation")
	}
}

type waylandFrameEvent struct {
	when     time.Time
	duration time.Duration
	key      bool
}
type waylandFrameSink chan waylandFrameEvent

func (s waylandFrameSink) WriteSample(frame media.Sample) error {
	select {
	case s <- waylandFrameEvent{when: time.Now(), duration: frame.Duration, key: stream.DecoderAccessUnitReady(frame.Data, false)}:
	default:
	}
	return nil
}

func TestWaylandVisibilityPipeWire(t *testing.T) {
	t.Run("foreground", func(t *testing.T) { testWaylandVisibilityPipeWire(t, 60, false) })
	t.Run("initially_hidden", func(t *testing.T) { testWaylandVisibilityPipeWire(t, 1, false) })
	t.Run("compatibility", func(t *testing.T) { testWaylandVisibilityPipeWire(t, 60, true) })
}

func testWaylandVisibilityPipeWire(t *testing.T, initial int, legacy bool) {
	socket := os.Getenv("XDESK_TEST_PIPEWIRE_SOCKET")
	if socket == "" {
		t.Skip("requires dedicated synthetic PipeWire fixture")
	}
	gst, err := exec.LookPath("gst-launch-1.0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	defer cancel()
	// The CLI receives a fresh restricted descriptor for each graph but
	// retains the same portal session and input authorization.
	opens := int32(1)
	if legacy {
		inspect, err := exec.LookPath("gst-inspect-1.0")
		if err != nil {
			t.Skip("requires gst-inspect-1.0 for compatibility fixture")
		}
		bin := t.TempDir()
		if err := os.Symlink(inspect, bin+"/gst-inspect-1.0"); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		opens = 3
	}
	portal, opened := newWaylandPipeWire(t, ctx, socket, opens)
	ps := &peerSession{targetFPS: 60, background: initial == 1, capDone: make(chan struct{})}
	input := &portalInput{}
	portal.bindVisibility(ps, input, initial)
	portal.visibility.refresh = func() int { return 60 }
	ps.portal.Store(input)
	a := new(Agent)
	sink := make(waylandFrameSink, 120)
	done := make(chan error, 1)
	go func() { done <- runWaylandGStreamerPipeWire(ctx, gst, portal, sink, initial, 2400) }()
	next := func() waylandFrameEvent {
		t.Helper()
		select {
		case sample := <-sink:
			return sample
		case err := <-done:
			t.Fatalf("unexpected exit: %v", err)
		case <-ctx.Done():
			t.Fatal("missing frame")
		}
		return waylandFrameEvent{}
	}
	if initial > 1 {
		for i := 0; i < 8; i++ {
			next()
		}
		a.handleControlPacket(ps, []byte(`{"type":"stream.visibility","hidden":true}`))
	}
	var first, last time.Time
	for i := 0; i < 3; {
		sample := next()
		if sample.duration != time.Second {
			continue
		}
		if i == 0 {
			first = sample.when
		}
		last = sample.when
		i++
	}
	elapsed := last.Sub(first)
	if elapsed < 1500*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("not 1Hz: %s over 2 intervals", elapsed)
	}
	resume := time.Now()
	a.handleControlPacket(ps, []byte(`{"type":"stream.visibility","hidden":false}`))
	frame := next()
	delay := frame.when.Sub(resume)
	if !frame.key || frame.duration != time.Second/60 || delay > 450*time.Millisecond {
		t.Fatalf("expected immediate 60Hz IDR after resume, got %+v after %s", frame, delay)
	}
	for i := 0; i < 10; i++ {
		next()
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker ignored cancellation")
	}
	t.Logf("remote opens=%d, 2 background intervals=%s, resumed IDR after %s", opened(), elapsed, delay)
	if ps.portal.Load() != input || opened() != opens {
		t.Fatal("input or capture session replaced")
	}
}

func TestWaylandVisibilityResumeUsesNewCap(t *testing.T) {
	p := &waylandPortal{ctx: t.Context()}
	ps := &peerSession{rootCtx: t.Context(), capDone: make(chan struct{})}
	input := &portalInput{}
	p.bindVisibility(ps, input, 120)
	p.visibility.refresh = func() int { return 144 }
	ps.portal.Store(input)
	a := new(Agent)
	hide := func() { a.handleControlPacket(ps, []byte(`{"type":"stream.visibility","hidden":true}`)) }
	show := func() { a.handleControlPacket(ps, []byte(`{"type":"stream.visibility","hidden":false}`)) }
	hide()
	show()
	if fps := p.visibility.current(1); fps != 120 {
		t.Fatalf("unchanged auto target resumed at %d", fps)
	}
	hide()
	ps.applied.FPS = capture.BackgroundFPS
	if a.applyVideoPreferences(ps, videoPreferences{FPSCap: 30}) {
		t.Fatal("hidden FPS change unexpectedly restarted capture")
	}
	show()
	if fps := p.visibility.current(1); fps != 30 {
		t.Fatalf("resumed at %d, expected newly requested 30 fps", fps)
	}
}
