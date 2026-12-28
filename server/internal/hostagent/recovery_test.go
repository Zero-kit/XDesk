package hostagent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

func TestMuteRestoresOnlyOwnChange(t *testing.T) {
	for _, initial := range []bool{true, false} {
		state := initial
		changes := 0
		var m localMute
		apply := func() (restoreMute, error) {
			current := "no"
			if state {
				current = "yes"
			}
			return muteCommand(current, "yes", "no", func(on bool) error { changes++; state = on; return nil })
		}
		m.begin(apply)
		m.begin(apply)
		if !state {
			t.Fatal("not muted")
		}
		m.end()
		m.end()
		if state != initial || initial && changes != 0 || !initial && changes != 2 {
			t.Fatalf("initial=%v state=%v changes=%d", initial, state, changes)
		}
	}
	if _, err := muteCommand("unknown", "yes", "no", nil); err == nil {
		t.Fatal("unknown mute state accepted")
	}
}

func TestMuteRestoreRetriesAfterLastSession(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	restored := make(chan struct{})
	attempts := 0
	a.mute = localMute{active: true, restore: func() error {
		attempts++
		if attempts == 1 {
			return errors.New("audio output temporarily unavailable")
		}
		close(restored)
		return nil
	}}
	a.restoreOutput()
	select {
	case <-restored:
	case <-time.After(5 * time.Second):
		t.Fatal("audio output was not restored by a retry")
	}
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	if a.mute.active || a.mute.retry != nil || attempts != 2 {
		t.Fatal("mute state was retained after output recovered")
	}
}

func TestNewPrivacySessionCancelsPendingUnmute(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	restores := 0
	a.mute = localMute{active: true, restore: func() error { restores++; return nil }}
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	a.scheduleMuteRestoreLocked(time.Hour)
	a.mute.begin(func() (restoreMute, error) {
		t.Fatal("new session should keep the existing mute and restore action")
		return nil, nil
	})
	if a.mute.retry != nil || restores != 0 {
		t.Fatal("new privacy session left a pending unmute")
	}
	if !a.mute.end() || restores != 1 {
		t.Fatal("ending the new session did not restore its inherited mute")
	}
}

func TestBlockedAPICancel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body); <-r.Context().Done() }))
	defer ts.Close()
	a := NewAgent(Config{ServerURL: ts.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := a.login(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
func TestSilenceAndResume(t *testing.T) {
	p, err := newOpusPacketizer()
	if err != nil {
		t.Fatal(err)
	}
	w := &opusTestWriter{}
	if err = p.push(make([]byte, opusPCMBytes*80), w); err != nil {
		t.Fatal(err)
	}
	if len(w.samples) != 3 {
		t.Fatal(len(w.samples))
	}
	data := make([]byte, opusPCMBytes)
	data[1] = 1
	if err = p.push(data, w); err != nil || len(w.samples) != 4 {
		t.Fatal(err, len(w.samples))
	}
}
func TestGPUSharingAndIsolation(t *testing.T) {
	var pool gpuPool
	makeSub := func() *gpuSubscriber {
		return &gpuSubscriber{meter: &captureCounters{}, frames: make(chan gpuSample, 1), states: make(chan captureState, 1)}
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

func TestPrivacyPreventsPreviewCapture(t *testing.T) {
	a := NewAgent(Config{PrivacyScreen: true})
	a.privacyActive.Store(true)
	a.capturePreviewRequest(context.Background(), "req-active", func(int) ([]byte, error) {
		t.Fatal("preview capture ran during privacy mode")
		return nil, nil
	})
}
