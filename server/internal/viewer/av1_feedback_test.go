package viewer

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestAV1SustainedDecoderPressure(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		received, shown, drops, late int
		want                         bool
	}{
		{"healthy 120", 120, 120, 0, 0, false},
		{"60 Hz presentation", 120, 60, 0, 0, false},
		{"static desktop", 5, 1, 4, 3, false},
		{"backlogged decoder", 120, 49, 12, 0, true},
		{"slow high throughput", 120, 119, 0, 70, true},
		{"small backlog", 120, 118, 0, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f av1Feedback
			x := av1Sample{codec: "AV1", fps: 120, received: tc.received, shown: tc.shown, dropped: tc.drops, late: tc.late}
			now := time.Now()
			for i := 0; i < 5; i++ {
				now = now.Add(time.Second)
				bad, _ := f.observe(x, now)
				if bad != (i == 4 && tc.want) {
					t.Fatalf("tick %d: %+v", i, f)
				}
			}
			x.owner.epoch++
			if bad, _ := f.observe(x, now.Add(time.Second)); bad {
				t.Fatal("carried a streak over a route change")
			}
		})
	}
}

func TestAV1PressureNeedsDistinctSamples(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		delay                     []int64
		stale, low, reduced, want bool
	}{
		{"single spike", []int64{100, 10, 10, 10}, false, false, false, false},
		{"no new pongs", []int64{100, -1, -1, -1}, false, false, false, false},
		{"stale host", []int64{100, 100, 100, 100}, true, false, false, false},
		{"static desktop", []int64{100, 100, 100}, false, true, false, false},
		{"regular pressure", []int64{90, 100, 100}, false, false, false, true},
		{"two second pongs", []int64{100, -1, 100, -1, 100}, false, false, false, true},
		{"long gap", []int64{100, -1, -1, -1, 100, 100}, false, false, false, false},
		{"ABR constrained", []int64{10, 10, 10}, false, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := av1Sample{mode: "ws-relay", codec: "H.265", quality: "original", fps: 120, received: 100, shown: 100, target: 12000, sentKbps: 11000, receivedKbps: 10500}
			if tc.low {
				x.received = 2
			}
			if tc.reduced {
				x.target = 8000
			}
			var f av1Feedback
			now := time.Now()
			for i, rtt := range append([]int64{10, 10}, tc.delay...) {
				now = now.Add(time.Second)
				x.rtt = rtt
				if i <= 2 || !tc.stale {
					x.host = av1HostRate{at: now, sent: 100, captured: 100}
				}
				_, limited := f.observe(x, now)
				if limited != (tc.want && i == len(tc.delay)+1) {
					t.Fatalf("tick %d: %+v", i, f)
				}
			}
		})
	}
}

func TestAV1ActiveOverloadAndLowerFPSRetry(t *testing.T) {
	for _, code := range []string{"av1_host_overloaded", "av1_decoder_overloaded"} {
		t.Run(code, func(t *testing.T) {
			s := NewSession(Config{DeviceOS: "windows", Quality: "balanced", FPSCap: 120, AV1: true}, Callbacks{})
			s.activeCodec = "AV1"
			s.gotFirstFrame.Store(true)
			conn := stallRelay(t, s)
			for range 4 {
				if code == "av1_host_overloaded" {
					s.handleControlText([]byte(`{"type":"stream.metrics","av1_overloaded":true}`))
				} else {
					s.noteAV1Overload(s.VideoOwner(), av1DecoderOverloaded)
				}
			}
			awaitRelaySignal(t, conn.started)
			close(conn.resume)
			s.relayWS.Stop()
			awaitRelaySignal(t, s.relayWS.Done())
			if len(conn.packets) != 1 {
				t.Fatalf("expected one change: %q", conn.packets)
			}
			var msg map[string]any
			if json.Unmarshal(conn.packets[0][1:], &msg) != nil || msg["codec"] != "h265" {
				t.Fatalf("bad fallback %v", msg)
			}
			s.activeCodec = "H.265"
			if s.MetricsData(0, 0).FallbackCode != code || s.autoAV1Candidate() {
				t.Fatal("missing overload guard")
			}
			s.SendStreamPrefs("", 60)
			if !s.autoAV1Candidate() {
				t.Fatal("lower load never reconsidered")
			}
			s.SendStreamPrefs("", 120)
			if s.autoAV1Candidate() {
				t.Fatal("repeated identical failing load")
			}
		})
	}
}

func TestAV1OverloadIgnoresInactiveAndManual(t *testing.T) {
	for _, cfg := range []Config{
		{DeviceOS: "windows", Codec: "av1"}, {DeviceOS: "windows", AV1: true, HDR10: true},
		{DeviceOS: "windows", AV1: true, Chroma444: true}, {DeviceOS: "Android 15", AV1: true},
	} {
		s := NewSession(cfg, Callbacks{})
		s.activeCodec = "AV1"
		s.noteAV1Overload(s.VideoOwner(), av1DecoderOverloaded)
		if s.av1.overload.Load() != nil {
			t.Fatalf("manual codec or fixed format affected: %v", cfg.Codec)
		}
	}
	s := NewSession(Config{DeviceOS: "windows", AV1: true, ParallelDirect: true}, Callbacks{})
	s.activeCodec = "AV1"
	relay := s.VideoOwner()
	child := NewSession(Config{DeviceOS: "windows", AV1: true}, Callbacks{})
	child.av1 = s.av1
	s.handover.active.Store(child)
	s.VideoDecodeFeedback(relay, 4, true)
	if relay.attempt.lateAV1.Load() != 0 || s.droppedFrames.Load() != 0 {
		t.Fatal("stale feedback accepted")
	}
	s.VideoDecodeFeedback(s.VideoOwner(), 3, true)
	if child.attempt.Load().lateAV1.Load() != 1 || child.attempt.Load().decoderDrops.Load() != 3 || child.droppedFrames.Load() != 3 {
		t.Fatal("lost active decoder feedback")
	}
	s.handleControlText([]byte(`{"type":"stream.metrics","av1_overloaded":true}`))
	if s.av1.overload.Load() != nil {
		t.Fatal("standby changed active codec")
	}
}

func TestAV1DisplayUpdateBeforeDisplayProbe(t *testing.T) {
	s := NewSession(Config{DeviceOS: "windows", AV1: true, FPSCap: 120}, Callbacks{})
	s.av1.display.Store(nil)
	if got := s.av1.blocked(120); got != 0 {
		t.Fatalf("uninitialized display rejected AV1: %d", got)
	}
	s.SetAV1Display(60, 120)
	if got := s.av1.display.Load(); got == nil || *got != (av1Display{60, 120}) {
		t.Fatalf("display limits were not initialized: %+v", got)
	}
	if got := s.av1.blocked(120); got != av1UnsupportedDisplay {
		t.Fatalf("display limit was ignored: %d", got)
	}
	new(Session).SetAV1Display(60, 120)
}

func TestAV1DisplayUpdateWithoutHEVC(t *testing.T) {
	s := NewSession(Config{DeviceOS: "windows", AV1: true, DisableHEVC: true, AV1MaxFPS: -1, FPSCap: 120}, Callbacks{})
	check := func(want string) {
		t.Helper()
		p := s.videoPreferences("", 120, s.preferredCodec(), "quic")
		if p["ws_hevc"] != false || p["codec"] != want {
			t.Fatalf("wrong codec %v", p)
		}
	}
	check("h264")
	s.SetAV1Display(60, 120)
	check("h264")
	s.SetAV1Display(60, 60)
	check("av1")
	rtc := s.rtcVideoCodecs([]webrtc.RTPCodecParameters{
		{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH265}},
		{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeAV1}},
	})
	if len(rtc) != 1 || rtc[0].MimeType != webrtc.MimeTypeAV1 {
		t.Fatal("unexpected HEVC in offer")
	}
	s.av1.failure.Store(av1HostFallback)
	check("h264")
}

func TestAV1PressureUpgradesOriginalOnce(t *testing.T) {
	s := NewSession(Config{AV1: true, DeviceOS: "windows", Quality: "original", FPSCap: 120, WaitForPresentation: true}, Callbacks{})
	s.activeCodec = "H.265"
	s.gotFirstFrame.Store(true)
	conn := stallRelay(t, s)
	x := av1Sample{owner: s.VideoOwner(), mode: "ws-relay", codec: "H.265", received: 110, shown: 110, target: 12000, sentKbps: 11000, receivedKbps: 10500}
	var feedback av1Feedback
	now := time.Now()
	for _, rtt := range []int64{10, 10, 80, -1, 92, -1, 85, -1, 12, 13} {
		now = now.Add(time.Second)
		x.host = av1HostRate{at: now, sent: 110}
		x.rtt = rtt
		s.observeAV1(&feedback, x, now)
	}
	awaitRelaySignal(t, conn.started)
	close(conn.resume)
	s.relayWS.Stop()
	awaitRelaySignal(t, s.relayWS.Done())
	if len(conn.packets) != 1 || !s.autoAV1Candidate() {
		t.Fatalf("upgrade repeated or lost: %q", conn.packets)
	}
	var change map[string]any
	if json.Unmarshal(conn.packets[0][1:], &change) != nil || change["codec"] != "av1" || change["auto_av1"] != true {
		t.Fatalf("wrong upgrade: %v", change)
	}
}

func TestAV1FeedbackPairsOffsetPongsAndMetrics(t *testing.T) {
	var f av1Feedback
	now := time.Now()
	x := av1Sample{mode: "quic", codec: "H.265", quality: "original", fps: 120, received: 100, shown: 100, target: 35000, sentKbps: 32000, receivedKbps: 30000}
	for i, rtt := range []int64{10, 10, 100, -1, 110, -1, 100, -1} {
		now = now.Add(time.Second)
		x.rtt = rtt
		if i%2 == 1 {
			x.host = av1HostRate{at: now, sent: 100}
		}
		_, limited := f.observe(x, now)
		if limited != (i == 7) {
			t.Fatalf("bad pressure at tick %d: %+v", i, f)
		}
	}
}
