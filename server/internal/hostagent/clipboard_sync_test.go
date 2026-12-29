package hostagent

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestClipboardEventsReadOnlyOnChangeAndStopWhenDisabled(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ps := &peerSession{rootCtx: ctx, relayCtrlCh: make(chan []byte, 8)}
	ps.setClipboardMode("text_image")
	mode, changed := ps.clipboardSubscription()
	events := make(chan struct{}, 1)
	images := make(chan struct{}, 4)
	text := make(chan struct{}, 4)
	reader := clipboardReader{
		revision: func() uint64 { return 0 },
		text:     func() string { text <- struct{}{}; return "fixture" },
		image:    func() ([]byte, bool) { images <- struct{}{}; return nil, false },
	}
	stopped := make(chan struct{})
	watcherStopped := make(chan struct{})
	go func() {
		defer close(stopped)
		p := clipboardPoll{ps: ps, mode: mode, changed: changed}
		p.run(ctx, reader, func(watchCtx context.Context, _ string) <-chan struct{} {
			go func() { <-watchCtx.Done(); close(watcherStopped) }()
			return events
		})
	}()
	read := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("expected clipboard read or shutdown")
		}
	}
	read(text)
	read(images)
	select {
	case <-text:
		t.Fatal("unchanged clipboard was read")
	case <-images:
		t.Fatal("unchanged image was read")
	case <-time.After(450 * time.Millisecond):
	}
	events <- struct{}{}
	read(text)
	read(images)
	ps.setClipboardMode("off")
	read(stopped)
	read(watcherStopped)
}

func TestClipboardSubscriptionAndIdlePolling(t *testing.T) {
	ctx := context.Background()
	a := NewAgent(Config{})
	ps := &peerSession{rootCtx: ctx, relayCtrlCh: make(chan []byte, 16)}
	var calls, texts, images int
	var rev uint64 = 1
	r := clipboardReader{
		revision: func() uint64 { calls++; return rev },
		text:     func() string { texts++; return "new clipboard" },
		image:    func() ([]byte, bool) { images++; return []byte("PNG"), true },
	}
	poll := func() *clipboardPoll {
		mode, changed := ps.clipboardSubscription()
		return &clipboardPoll{ps: ps, mode: mode, changed: changed}
	}
	poll().sample(ctx, r, false)
	if calls != 0 {
		t.Fatal("clipboard opened before opt-in")
	}
	a.handleControlPacket(ps, []byte(`{"type":"stream.prefs","clipboard_mode":"text_only"}`))
	// stream.prefs also sends the current capture state.
	select {
	case frame := <-ps.relayCtrlCh:
		if !bytes.Contains(frame, []byte("stream.state")) {
			t.Fatalf("unexpected control packet %q", frame)
		}
	default:
		t.Fatal("missing capture state")
	}
	p := poll()
	p.sample(ctx, r, true)
	for i := 0; i < 1000; i++ {
		p.sample(ctx, r, false)
	}
	if texts != 0 || images != 0 || len(ps.relayCtrlCh) != 0 {
		t.Fatal("unchanged clipboard was read or sent")
	}
	rev++
	p.sample(ctx, r, false)
	if texts != 1 || images != 0 || len(ps.relayCtrlCh) != 1 {
		t.Fatalf("text-only reads=%d images=%d frames=%d", texts, images, len(ps.relayCtrlCh))
	}
	a.handleControlPacket(ps, []byte(`{"type":"clipboard.prefs","clipboard_mode":"text_image"}`))
	p = poll()
	p.sample(ctx, r, true)
	rev++
	p.sample(ctx, r, false)
	if images != 1 || len(ps.relayCtrlCh) != 4 {
		t.Fatalf("missing image or text, images=%d frames=%d", images, len(ps.relayCtrlCh))
	}
	a.handleControlPacket(ps, []byte(`{"type":"clipboard.prefs","clipboard_mode":"off"}`))
	prev := calls
	rev++
	p.sample(ctx, r, false)
	poll().sample(ctx, r, false)
	if calls != prev {
		t.Fatal("read after unsubscribe")
	}
}

func TestClipboardDisableDuringReadSuppressesOldContents(t *testing.T) {
	ps := &peerSession{relayCtrlCh: make(chan []byte, 4)}
	ps.setClipboardMode("text_image")
	mode, changed := ps.clipboardSubscription()
	r := clipboardReader{
		revision: func() uint64 { return 0 },
		text: func() string {
			ps.setClipboardMode("off")
			ps.setClipboardMode("text_image")
			return "previous session"
		},
		image: func() ([]byte, bool) { t.Fatal("stale image read"); return nil, false },
	}
	p := clipboardPoll{ps: ps, mode: mode, changed: changed, ticks: 2}
	p.sample(context.Background(), r, false)
	if len(ps.relayCtrlCh) != 0 {
		t.Fatal("sent clipboard after mode change")
	}
}

func BenchmarkIdleClipboard(b *testing.B) {
	ps := &peerSession{}
	ps.setClipboardMode("text_image")
	mode, changed := ps.clipboardSubscription()
	p := clipboardPoll{ps: ps, mode: mode, changed: changed, revision: 10}
	r := clipboardReader{revision: func() uint64 { return 10 }}
	b.ReportAllocs()
	for b.Loop() {
		p.sample(context.Background(), r, false)
	}
}

func TestClipboardBackpressureRetriesOnlyPendingContent(t *testing.T) {
	ctx := context.Background()
	ps := &peerSession{rootCtx: ctx, relayCtrlCh: make(chan []byte, 2)}
	ps.setClipboardMode("text_image")
	mode, changed := ps.clipboardSubscription()
	p := clipboardPoll{ps: ps, mode: mode, changed: changed}
	rev := uint64(1)
	reads := 0
	r := clipboardReader{
		revision: func() uint64 { return rev },
		text:     func() string { reads++; return "current" },
		image:    func() ([]byte, bool) { return []byte("PNG"), true },
	}
	p.sample(ctx, r, true)
	rev++
	p.sample(ctx, r, false)
	check := func(kind string) {
		t.Helper()
		if len(ps.relayCtrlCh) == 0 || !bytes.Contains(<-ps.relayCtrlCh, []byte(kind)) {
			t.Fatalf("missing %s", kind)
		}
	}
	check("clipboard.text")
	check("clipboard.image.start")
	// The previous poll could not enqueue the last chunk. Send the
	// complete image again, without duplicating the successful text.
	p.sample(ctx, r, false)
	check("clipboard.image.start")
	check("clipboard.image.chunk")
	p.sample(ctx, r, false)
	if reads != 1 || len(ps.relayCtrlCh) > 0 {
		t.Fatal("did not return to idle polling")
	}
	rev++
	r.text = func() string { reads++; return "changed" }
	ps.relayCtrlCh <- nil
	ps.relayCtrlCh <- nil
	for i := 0; i < 100; i++ {
		p.sample(ctx, r, false)
	}
	if reads != 4 {
		t.Fatalf("unbounded retries, reads=%d", reads)
	}
	<-ps.relayCtrlCh
	<-ps.relayCtrlCh
	rev++
	p.sample(ctx, r, false)
	check("clipboard.text")
}
