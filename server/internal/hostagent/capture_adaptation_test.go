package hostagent

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/adaptation"
)

func TestAdaptiveScaleAfterRelayPromotion(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		source, want int
		retina       bool
	}{{3840, 3840, false}, {3840, 2048, true}, {1920, 0, false}, {1920, 0, true}} {
		var p resizePlan
		w, _ := ScaledEncodeSize(tc.source, 1080, 6000)
		p.update(now, tc.source, w, 7500, tc.retina)
		p.update(now.Add(2*time.Second), tc.source, w, 15000, tc.retina)
		expectedRate := 0
		if tc.want > 0 {
			expectedRate = 15000
		}
		if p.long != tc.want || p.take(now.Add(2*time.Second)) != 0 || p.take(now.Add(3*time.Second)) != expectedRate {
			t.Fatalf("source=%d retina=%t plan=%+v", tc.source, tc.retina, p)
		}
		if tc.want != 0 {
			p.update(now.Add(4*time.Second), tc.source, tc.want, 5000, tc.retina)
			if p.take(now.Add(8*time.Second)) != 0 || p.take(now.Add(15*time.Second)) != 5000 {
				t.Fatal("resize cooldown did not survive the reopen")
			}
		}
	}
	var p resizePlan
	p.update(now, 3840, 1920, 6500, false)
	p.update(now.Add(time.Second), 3840, 1920, 5900, false)
	if p.take(now.Add(time.Minute)) != 0 {
		t.Fatal("a transient spike in throughput triggered a resize")
	}
	p.update(now, 3072, 2048, 35000, true)
	if p.long != 2880 {
		t.Fatal("lost macOS high-resolution capture limit")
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
		applied:     captureState{FPS: 60, Pipeline: "FFmpeg(ddagrab+av1_nvenc)", Bitrate: 6000, EncoderKbps: 6000},
	}
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{bitrate: ps.bitrateCh, ceiling: ps.captureCeiling, abr: ps.abr})
	var rates []int
	err := refreshableFFmpeg(ctx, 6000, func(child context.Context, kbps int) error {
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
	var state captureState
	if len(ps.relayCtrlCh) == 0 || json.Unmarshal((<-ps.relayCtrlCh)[1:], &state) != nil || state.EncoderKbps != 6000 || state.TargetKbps != 4500 {
		t.Fatalf("unconfirmed change reported as applied: %+v", state)
	}
}

func TestCLIRatePolicy(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		target, ceiling int
		last, want      time.Time
	}{
		{6000, 6000, now, time.Time{}},
		{4500, 6000, time.Time{}, now.Add(2 * time.Second)},
		{4500, 4500, now, now},
		{4500, 6000, now, now.Add(10 * time.Second)},
		{2500, 6000, now, now.Add(3 * time.Second)},
		{8500, 8500, time.Time{}, now.Add(6 * time.Second)},
	} {
		if got := cliRateDeadline(now, tc.last, 6000, tc.target, tc.ceiling); got != tc.want {
			t.Errorf("rate=%d ceiling=%d: got %v, want %v", tc.target, tc.ceiling, got, tc.want)
		}
	}
	var retune cliRetune
	retune.update(now, time.Time{}, 6000, 8000, 15000)
	for step := 1; step <= 5; step++ {
		if retune.update(now.Add(time.Duration(step)*time.Second), time.Time{}, 6000, 8000+1000*step, 15000) {
			t.Fatal("recovery kept postponing the reopen")
		}
	}
	if !retune.update(now.Add(time.Second), time.Time{}, 6000, 4500, 15000) || retune.due != now.Add(3*time.Second) {
		t.Fatal("congestion did not supersede the pending recovery")
	}
	if !retune.update(now.Add(2*time.Second), time.Time{}, 6000, 6000, 15000) || !retune.due.IsZero() {
		t.Fatal("transient drop was not cancelled")
	}
	args := []string{"-b:v", "6000k", "-maxrate", "6000k", "-bufsize", "12000k", "-g", "60"}
	if updated := ffmpegRateArgs(args, 4500); !slices.Equal(updated, []string{"-b:v", "4500k", "-maxrate", "4500k", "-bufsize", "9000k", "-g", "60"}) || args[1] != "6000k" {
		t.Fatalf("incorrect rate arguments: %v (original %v)", updated, args)
	}
}

func TestAV1FastPathAndFallback(t *testing.T) {
	for _, tc := range []struct {
		prefer    string
		vendor    uint32
		candidate string
	}{
		{"", 0x10de, "ddagrab+av1_nvenc"}, {"auto", 0x8086, "ddagrab+av1_qsv"}, {"nvenc", 0x1002, "ddagrab+av1_nvenc"}, {"", 0x1002, "ddagrab+av1_amf"},
	} {
		var selected []string
		for _, c := range windowsDXGICandidates(60, 5000, true, true, false, false, 0, 0) {
			if c.isAV1 && fastAV1Candidate(c.name, tc.prefer, tc.vendor) {
				selected = append(selected, c.name)
			}
		}
		if !slices.Equal(selected, []string{tc.candidate}) {
			t.Errorf("prefer=%q vendor=%x: %v", tc.prefer, tc.vendor, selected)
		}
	}
	var failures probeFailures
	now := time.Now()
	failures.remember("nvenc", now)
	if !failures.skip("nvenc", now) || failures.skip("qsv", now) || failures.skip("nvenc", now.Add(2*time.Minute)) {
		t.Fatal("failed probes must be scoped and expire")
	}
	a := new(Agent)
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 8)}
	a.seedRelayMedia(ps, []byte(`{"type":"stream.prefs","codec":"av1","auto_av1":true,"ws_hevc":true}`))
	if !ps.autoAV1 || ps.targetCodec != codecAV1 || ps.hevcHint == nil || !*ps.hevcHint {
		t.Fatal("auto AV1 preference missing from first frame")
	}
	ps.applied = captureState{FPS: 60, AV1Fallback: true, encodedCodec: codecHEVC}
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

func TestScenePacing(t *testing.T) {
	now := time.Unix(1, 0)
	base := time.Second / 60
	var s scenePacing
	var plan resizePlan
	plan.update(now, 2560, 2560, 3000, false)
	for i := range 3 {
		s.observe(now.Add(time.Duration(i)*500*time.Millisecond), true)
		period, hold := s.cadence(base, 2560, &plan)
		if hold != (i == 2) || (hold && period != time.Second/20) {
			t.Fatalf("window %d: period=%v hold=%v", i, period, hold)
		}
	}
	if period, hold := s.cadence(base, 1280, &plan); hold || period != base {
		t.Fatal("must not defer an equal or larger target")
	}
	for range 5 {
		s.observe(now.Add(1100*time.Millisecond), true)
	}
	if period, hold := s.cadence(base, 2560, &plan); hold || period != base {
		t.Fatal("motion must release the pending resize")
	}
	if plan.take(now.Add(4*time.Second)) != 3000 {
		t.Fatal("lost pending target")
	}
}
