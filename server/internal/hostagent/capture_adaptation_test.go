package hostagent

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/adaptation"
	"xdesk/server/internal/hostagent/capture"
)

func TestMediaX11HotBitrate(t *testing.T) {
	ps := &peerSession{
		applied:   capture.State{Pipeline: "X11 + xdesk_media (libopenh264)", FPS: 15, Bitrate: 2400},
		bitrateCh: make(chan int, 1), abr: adaptation.New(2400),
	}
	now := time.Now()
	for _, loss := range []float64{0, 1, 5} {
		if next, changed := ps.abr.ObserveLoss(loss, now); changed {
			new(Agent).pushHotBitrate(ps, next)
		}
	}
	select {
	case got := <-ps.bitrateCh:
		if got != 1800 || ps.applied.Bitrate != got {
			t.Fatalf("unexpected X11 target %d, applied %d", got, ps.applied.Bitrate)
		}
	default:
		t.Fatal("no X11 encoder target after loss")
	}
}

func TestABRReopensSameCLICandidate(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a := new(Agent)
	ps := &peerSession{
		rootCtx: ctx, abr: adaptation.New(6000), targetBitrateKbps: 6000, bitrateCh: make(chan int, 1),
		relayCtrlCh: make(chan []byte, 4),
		applied:     capture.State{FPS: 60, Pipeline: "FFmpeg(ddagrab+av1_nvenc)", Bitrate: 6000, EncoderKbps: 6000},
	}
	ctx = capture.WithOptions(ctx, capture.Options{Bitrate: ps.bitrateCh, Ceiling: ps.captureCeiling, ABR: ps.abr})
	var rates []int
	err := capture.RefreshableFFmpeg(ctx, 6000, func(child context.Context, kbps int) error {
		rates = append(rates, kbps)
		if len(rates) == 1 {
			next, _ := ps.abr.OnCongestionDrop(time.Now())
			a.pushHotBitrate(ps, next)
			<-child.Done()
			return child.Err()
		}
		return nil
	})
	if err != nil || !slices.Equal(rates, []int{6000, 4500}) {
		t.Fatalf("CLI did not open at the reduced target, rates=%v, err=%v", rates, err)
	}
	var state capture.State
	if len(ps.relayCtrlCh) == 0 || json.Unmarshal((<-ps.relayCtrlCh)[1:], &state) != nil || state.EncoderKbps != 6000 || state.TargetKbps != 4500 {
		t.Fatalf("unconfirmed change reported as applied: %+v", state)
	}
}

func TestAV1FallbackPreferences(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 8)}
	a.seedRelayMedia(ps, []byte(`{"type":"stream.prefs","codec":"av1","auto_av1":true,"ws_hevc":true}`))
	if !ps.autoAV1 || ps.targetCodec != codecAV1 || ps.hevcHint == nil || !*ps.hevcHint {
		t.Fatal("auto AV1 preference missing from first frame")
	}
	ps.applied = capture.State{FPS: 60, AV1Fallback: true, EncodedCodec: codecHEVC}
	if a.applyVideoPreferences(ps, videoPreferences{Codec: codecHEVC}) || ps.autoAV1 || ps.targetCodec != codecHEVC {
		t.Fatal("acknowledging the active fallback should not restart capture")
	}
	if !a.applyVideoPreferences(ps, videoPreferences{Codec: codecAV1}) || ps.autoAV1 {
		t.Fatal("explicit AV1 retry should probe the full list")
	}
}

func TestRTCCodecMatchesHostCapture(t *testing.T) {
	// The in-band stream.prefs omits the initial auto_av1 offer flag.
	ps := &peerSession{rootCtx: t.Context(), targetCodec: codecAV1, autoAV1: true, videoTrack: &rtcWriter{codec: codecAV1}}
	if new(Agent).applyVideoPreferences(ps, videoPreferences{Codec: codecAV1}) || !ps.autoAV1 {
		t.Fatal("in-band preferences restarted a negotiated AV1 track")
	}
	sdp := "a=rtpmap:96 H264/90000\na=rtpmap:98 H265/90000\na=rtpmap:100 AV1/90000\n"
	for _, tc := range []struct {
		os, request         string
		wayland, nativeOnly bool
		want                string
	}{
		{"linux", "auto", false, false, codecH264},
		{"linux", codecHEVC, false, false, codecH264},
		{"linux", codecAV1, true, false, codecH264},
		{"linux", codecAV1, false, false, codecAV1},
		{"windows", codecAV1, false, true, codecHEVC},
		{"windows", codecAV1, false, false, codecAV1},
		{"darwin", codecAV1, false, false, codecHEVC},
	} {
		if got := rtcCaptureCodec(sdp, tc.request, tc.os, tc.wayland, tc.nativeOnly); got != tc.want {
			t.Errorf("%+v: negotiated %s", tc, got)
		}
	}
}
