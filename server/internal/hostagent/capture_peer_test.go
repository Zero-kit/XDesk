package hostagent

import (
	"context"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/adaptation"
	"xdesk/server/internal/hostagent/capture"
)

type recordingSampleWriter struct {
	samples [][]byte
}

func (r *recordingSampleWriter) WriteSample(s media.Sample) error {
	r.samples = append(r.samples, append([]byte(nil), s.Data...))
	return nil
}

func TestMutedAudioStopsTransmission(t *testing.T) {
	rec := &recordingSampleWriter{}
	ps := &peerSession{audioTrack: rec}
	a := &Agent{}
	w := sessionAudioWriter{ps}
	for _, raw := range []string{`{"type":"audio.prefs","audio_enabled":false}`, `{"type":"audio.prefs","audio_enabled":true}`} {
		a.handleControlPacket(ps, []byte(raw))
		w.WriteSample(media.Sample{Data: []byte{1}})
	}
	if len(rec.samples) != 1 {
		t.Fatalf("sent %d samples", len(rec.samples))
	}
}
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

// Exercise the real peer, ABR and shared-pool channels without a Windows GPU.
func TestPooledGPUReceivesABR(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ps := &peerSession{rootCtx: ctx, abr: adaptation.New(15000), targetBitrateKbps: 15000, bitrateCh: make(chan int, 1),
		applied: capture.State{FPS: 60, Bitrate: 15000, Pipeline: "DXGI + D3D11 + Hardware MFT H.264"}}
	ctx = capture.WithOptions(ctx, capture.Options{Display: 1, Bitrate: ps.bitrateCh})
	started := make(chan context.Context, 2)
	run := func(ctx context.Context, _ SampleWriter, _, _ int) error {
		started <- ctx
		<-ctx.Done()
		return ctx.Err()
	}
	var pool capture.Pool
	done := make(chan error, 1)
	go func() { done <- pool.Stream(ctx, &recordingSampleWriter{}, 60, 15000, run) }()
	encoder := gpuTestReceive(t, started)
	rates := capture.OptionsFrom(encoder).Bitrate
	a := new(Agent)
	for _, rtt := range []string{"20", "90", "90"} {
		a.handleControlPacket(ps, []byte(`{"type":"abr.telemetry","rtt_ms":`+rtt+`}`))
	}
	if next := gpuTestReceive(t, rates); next != 9000 {
		t.Fatalf("ABR sent %d kbps, want 9000", next)
	}
	a.handleControlPacket(ps, []byte(`{"type":"stream.prefs","abr_enabled":false}`))
	if next := gpuTestReceive(t, rates); next != 15000 {
		t.Fatalf("missing restoration, got %d", next)
	}
	cancel()
	gpuTestReceive(t, done)
	if len(started) != 0 || encoder.Err() == nil {
		t.Fatal("retune restarted or leaked an encoder")
	}
}

func TestEncoderReopenUsesLatestTarget(t *testing.T) {
	ps := &peerSession{targetBitrateKbps: 3000, abr: adaptation.New(3000)}
	ctrl := capture.Options{Ceiling: ps.captureCeiling, ABR: ps.abr}
	initial := ctrl.OpenBitrate(15000)
	if initial != 3000 {
		t.Fatalf("initial rate=%d", initial)
	}
	ps.targetBitrateKbps = 12000
	ps.abr.SetCeiling(12000)
	if got := ctrl.OpenBitrate(initial); got != 12000 {
		t.Fatalf("stale initial limit restored after a raise: %d", got)
	}
	ps.abr.OnCongestionDrop(time.Now())
	if got := ctrl.OpenBitrate(initial); got != 9000 {
		t.Fatalf("lost ABR adjustment on encoder reopen: %d", got)
	}
	ps.targetBitrateKbps = 1500
	if got := ctrl.OpenBitrate(initial); got != 1500 {
		t.Fatalf("rate exceeded the current route cap: %d", got)
	}
}
