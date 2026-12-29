package viewer

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestAutoAV1Policy(t *testing.T) {
	tests := []struct {
		name      string
		config    Config
		want      string
		auto, hdr bool
	}{
		{"eco", Config{DeviceOS: "Windows 11", AV1: true, Quality: "eco"}, "av1", true, false},
		{"limited", Config{DeviceOS: "linux", AV1: true, VideoLimitKbps: 6000, FPSCap: 60}, "av1", true, false},
		{"balanced", Config{DeviceOS: "windows", AV1: true, Quality: "balanced", FPSCap: 60}, "av1", true, false},
		{"balanced 120", Config{DeviceOS: "windows", AV1: true, Quality: "balanced", FPSCap: 120}, "av1", true, false},
		{"fast display", Config{DeviceOS: "windows", AV1: true, Quality: "eco", FPSCap: 120}, "av1", true, false},
		{"original", Config{DeviceOS: "windows", AV1: true, Quality: "original", FPSCap: 120}, "auto", false, false},
		{"limited original", Config{DeviceOS: "windows", AV1: true, Quality: "original", VideoLimitKbps: 15000, FPSCap: 120}, "av1", true, false},
		{"slow decoder", Config{DeviceOS: "windows", AV1: true, Quality: "balanced", AV1MaxFPS: 60, FPSCap: 120}, "auto", false, false},
		{"remote 60hz", Config{DeviceOS: "windows", AV1: true, Quality: "balanced", AV1MaxFPS: 60, FPSCap: 120, DeviceRefresh: 60}, "av1", true, false},
		{"unavailable resolution", Config{DeviceOS: "windows", AV1: true, AV1MaxFPS: -1}, "auto", false, false},
		{"no decoder", Config{DeviceOS: "windows", Quality: "eco"}, "auto", false, false},
		{"no host encoder", Config{DeviceOS: "darwin", AV1: true, Quality: "eco"}, "auto", false, false},
		{"fixed encoder", Config{DeviceOS: "Android 15", AV1: true, Quality: "eco"}, "auto", false, false},
		{"hdr", Config{DeviceOS: "windows", AV1: true, Quality: "eco", HDR10: true}, "h265", false, true},
		{"chroma", Config{DeviceOS: "windows", AV1: true, Quality: "eco", Chroma444: true}, "h264", false, false},
		{"manual AV1", Config{DeviceOS: "windows", Codec: "av1", Quality: "eco", FPSCap: 120}, "av1", false, false},
		{"manual HEVC", Config{DeviceOS: "windows", Codec: "h265", Quality: "eco", AV1: true}, "h265", false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSession(tc.config, Callbacks{})
			if codec := s.rtcOfferCodec(); codec != tc.want || s.automaticAV1Request(codec) != tc.auto {
				t.Fatalf("RTC offer codec=%s, want %s (auto AV1=%t)", codec, tc.want, tc.auto)
			}
			for _, mode := range []string{"ws-relay", "quic"} {
				p := s.videoPreferences(tc.config.Quality, tc.config.FPSCap, s.preferredCodec(), mode)
				if p["codec"] != tc.want || (p["auto_av1"] == true) != tc.auto || p["hdr10"] != tc.hdr || p["ws_hevc"] != (tc.want != "h264") {
					t.Fatalf("%s preferences %v", mode, p)
				}
			}
		})
	}
}

func TestAV1FallbackRequiresHostAcknowledgement(t *testing.T) {
	for _, pref := range []string{"auto", "av1"} {
		s := NewSession(Config{DeviceOS: "windows", Codec: pref, Quality: "eco", AV1: true}, Callbacks{})
		s.activeCodec = "H.265"
		s.handleControlText([]byte(`{"type":"stream.state","pipeline":"HEVC"}`))
		if s.av1.failure.Load() != 0 || s.MetricsData(0, 0).FallbackReason != "" {
			t.Fatal("inferred an AV1 failure from an earlier capture")
		}
		s.handleControlText([]byte(`{"type":"stream.state","pipeline":"HEVC","av1_fallback":true}`))
		if data := s.MetricsData(0, 0); data.FallbackCode != "av1_host" || data.FallbackReason == "" {
			t.Fatalf("missing host fallback notice %#v", data)
		}
		s.resetAttempt()
		for _, mode := range []string{"ws-relay", "quic"} {
			p := s.videoPreferences("eco", 60, s.preferredCodec(), mode)
			if p["codec"] != "h265" || p["auto_av1"] != nil {
				t.Fatalf("%s failed encoder probed again: %v", mode, p)
			}
		}
		if NewSession(s.cfg, Callbacks{}).av1.failure.Load() != 0 {
			t.Fatal("AV1 encoder failure leaked into another session")
		}
	}
}

func TestQUICReleaseProbeCodecAfterChromaToggle(t *testing.T) {
	for _, codec := range []string{"auto", "h265", "av1", "h264"} {
		t.Run(codec, func(t *testing.T) {
			root := NewSession(Config{Codec: codec, Chroma444: true, ParallelDirect: true}, Callbacks{})
			child := NewSession(Config{Codec: codec, Chroma444: true}, Callbacks{})
			child.ctx, child.cancel = context.WithCancel(context.Background())
			defer child.cancel()
			child.transportMode = "quic"
			child.probeCodec = "h264"
			child.preferH264.Store(true)
			root.handover.active.Store(child)
			root.handover.render = time.NewTimer(time.Minute)
			if !root.confirmNativeDirect(child) {
				t.Fatal("failed confirmation")
			}
			defer root.handover.warm.Stop()
			if child.preferredCodec() != "h264" {
				t.Fatal("4:4:4 no longer active")
			}
			root.SetChroma444(false)
			if got := child.preferredCodec(); got != codec {
				t.Fatalf("after disabling 4:4:4 got %q, want %q", got, codec)
			}
		})
	}
}

func TestHDRRelaySurvivesSDRCandidate(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true, HDR10: true}, Callbacks{})
	root.transportMode = "ws-relay"
	root.connected.Store(true)
	root.gotFirstFrame.Store(true)
	root.mainDisplay.Store(true)
	root.hdr10Active.Store(true)
	child := NewSession(Config{HDR10: true}, Callbacks{})
	child.ctx, child.cancel = context.WithCancel(context.Background())
	defer child.cancel()
	child.transportMode = "quic"
	root.handover.trial = child
	root.handover.profile = root.relayProfile()
	root.promoteNativeDirect(root.attempt.Load(), child)
	if child.ctx.Err() == nil || root.routed() != root {
		t.Fatal("did not reject an SDR-only direct frame before suspending HDR relay")
	}
	rtc := NewSession(Config{HDR10: true}, Callbacks{})
	rtc.ctx, rtc.cancel = context.WithCancel(context.Background())
	defer rtc.cancel()
	rtc.probeHDR10 = true
	rtc.fallbackToWebRTC(rtc.attempt.Load())
	if rtc.ctx.Err() == nil || rtc.pc != nil {
		t.Fatal("started an SDR-only RTC candidate after failed HDR QUIC")
	}
}

func TestDecoderCallbacksBoundToVideoOwner(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true, HDR10: true}, Callbacks{})
	root.gotFirstFrame.Store(true)
	relay := root.VideoOwner()
	child := NewSession(root.cfg, Callbacks{})
	child.gotFirstFrame.Store(true)
	child.hdr10Rejected = root.hdr10Rejected
	root.handover.active.Store(child)
	for _, stale := range []VideoOwner{relay, {}} {
		root.VideoPresentedFor(stale)
		root.VideoDecoderFailedFor(stale, true, false)
	}
	if child.attempt.Load().watch.presented || root.hdr10Rejected.Load() {
		t.Fatal("late relay output accepted")
	}
	direct := root.VideoOwner()
	root.VideoPresentedFor(direct)
	if !child.attempt.Load().watch.presented {
		t.Fatal("missing direct presentation")
	}
	root.attempt.Load().videoEpoch.Add(1)
	root.handover.active.Store(nil)
	root.VideoPresentedFor(relay)
	root.VideoDecoderFailedFor(direct, true, false)
	if root.attempt.Load().watch.presented || root.hdr10Rejected.Load() {
		t.Fatal("old callback accepted after returning to WS")
	}
	current := root.VideoOwner()
	root.resetAttempt()
	root.VideoDecoderFailedFor(current, true, false)
	if root.hdr10Rejected.Load() {
		t.Fatal("old callback accepted after reconnect")
	}
}

func TestDecoderProfileFallbacks(t *testing.T) {
	for _, tc := range []struct {
		codec  string
		hdr    bool
		reason string
	}{
		{"AV1", false, "av1_decoder"}, {"H.265", true, "hdr_output"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			cfg := Config{DeviceOS: "windows", AV1: true, HDR10: tc.hdr, Quality: "eco"}
			root := NewSession(cfg, Callbacks{})
			root.activeCodec = tc.codec
			conn := stallRelay(t, root)
			for range 4 {
				root.VideoDecoderFailedFor(root.VideoOwner(), tc.hdr, false)
			}
			awaitRelaySignal(t, conn.started)
			close(conn.resume)
			root.relayWS.Stop()
			awaitRelaySignal(t, root.relayWS.Done())
			if len(conn.packets) != 1 {
				t.Fatalf("expected single profile change, got %q", conn.packets)
			}
			root.activeCodec = "H.265"
			p := root.videoPreferences("eco", 60, root.preferredCodec(), "ws-relay")
			if p["codec"] != "h265" || p["hdr10"] != false || root.MetricsData(0, 0).FallbackCode != tc.reason {
				t.Fatalf("expected HEVC SDR fallback with %s, got %v", tc.reason, p)
			}
		})
	}
}

func TestLazyAV1ProbeCoalescesQualityChange(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		available, superseded bool
		want                  string
	}{
		{"available", true, false, "av1"}, {"unavailable", false, false, "auto"}, {"superseded", true, true, "auto"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			s := NewSession(Config{ParallelDirect: true, DeviceOS: "windows", Quality: "original", FPSCap: 120, ProbeAV1: func() bool {
				close(started)
				<-release
				return tc.available
			}}, Callbacks{})
			conn := stallRelay(t, s)
			s.gotFirstFrame.Store(true)
			s.VideoPresentedFor(s.VideoOwner())
			if s.av1.probed.Load() {
				t.Fatal("original quality forced a hardware probe")
			}
			sent := make(chan struct{})
			go func() {
				s.SendStreamPrefs("eco", 60)
				close(sent)
			}()
			awaitRelaySignal(t, started)
			awaitRelaySignal(t, sent)
			if tc.superseded {
				s.SendStreamPrefs("original", 120)
			}
			close(release)
			awaitRelaySignal(t, conn.started)
			if tc.available {
				deadline := time.Now().Add(time.Second)
				for !s.av1.available.Load() && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				if !s.av1.available.Load() {
					t.Fatal("missing deferred probe result")
				}
				// Synchronize with the final eligibility check, including
				// the case where the original preference has been replaced.
				s.handover.mu.Lock()
				s.handover.mu.Unlock()
			}
			close(conn.resume)
			s.relayWS.Stop()
			awaitRelaySignal(t, s.relayWS.Done())
			if len(conn.packets) != 1 {
				t.Fatalf("wanted one combined preference, got %q", conn.packets)
			}
			var p map[string]any
			if err := json.Unmarshal(conn.packets[0][1:], &p); err != nil {
				t.Fatal(err)
			}
			if p["codec"] != tc.want || (p["fps_cap"] == float64(120)) != tc.superseded || (p["quality"] == "original") != tc.superseded {
				t.Fatalf("wrong deferred preference %#v", p)
			}
		})
	}
}

func TestLocalProbeFailureDisclosure(t *testing.T) {
	for _, tc := range []struct {
		cfg  Config
		code string
	}{
		{Config{AV1Unavailable: true}, "av1_unavailable"},
		{Config{HDR10Unavailable: true}, "hdr_unavailable"},
	} {
		s := NewSession(tc.cfg, Callbacks{})
		s.activeCodec = "H.265"
		if got := s.MetricsData(0, 0); got.FallbackCode != tc.code || got.FallbackReason == "" {
			t.Fatalf("missing local capability reason: %#v", got)
		}
	}
}

func TestChromaRejectionRestoresCodecOnRelay(t *testing.T) {
	for _, cause := range []string{"host", "decoder"} {
		t.Run(cause, func(t *testing.T) {
			reports := 0
			s := NewSession(Config{Codec: "h265", Chroma444: true, ParallelDirect: true}, Callbacks{
				OnChroma444: func(requested, active bool) {
					if requested && !active {
						reports++
					}
				},
			})
			conn := stallRelay(t, s)
			if cause == "host" {
				s.handleControlText([]byte(`{"type":"stream.state","pipeline":"fallback","requested_chroma_444":true}`))
			} else {
				s.rejectNative444(s.VideoOwner())
			}
			awaitRelaySignal(t, conn.started)
			close(conn.resume)
			s.relayWS.Stop()
			awaitRelaySignal(t, s.relayWS.Done())
			if len(conn.packets) != 1 || reports != 1 {
				t.Fatalf("wanted a single fallback, packets=%q reports=%d", conn.packets, reports)
			}
			var p map[string]any
			if json.Unmarshal(conn.packets[0][1:], &p) != nil || p["codec"] != "h265" || p["chroma_444"] != false || !s.cfg.Chroma444 {
				t.Fatalf("did not restore saved codec: %v", p)
			}
		})
	}
}

func TestNativeProbeAbortsWhenRelayProfileChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Session)
	}{
		{"fps before new IDR", func(s *Session) { s.SendStreamPrefs("balanced", 120) }},
		{"codec", func(s *Session) { s.activeCodec = "H.265" }},
		{"range", func(s *Session) { s.hdr10Active.Store(true) }},
		{"chroma", func(s *Session) { s.SetChroma444(true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSession(Config{DeviceOS: "Windows", Quality: "eco", FPSCap: 60, AV1: true, AV1MaxFPS: 60, ParallelDirect: true}, Callbacks{})
			s.transportMode = "ws-relay"
			s.activeCodec = "AV1"
			s.connected.Store(true)
			s.gotFirstFrame.Store(true)
			s.mainDisplay.Store(true)
			candidate := NewSession(Config{AV1: true}, Callbacks{})
			candidate.ctx, candidate.cancel = context.WithCancel(context.Background())
			defer candidate.cancel()
			m := s.handover
			m.trial, m.profile = candidate, s.relayProfile()
			tc.change(s)
			s.promoteNativeDirect(s.attempt.Load(), candidate)
			if candidate.ctx.Err() == nil || s.routed() != s || m.deferred != "stream-profile-changed" {
				t.Fatalf("kept a stale candidate, deferred=%q", m.deferred)
			}
		})
	}
}

func TestQUICReevaluatesCodecAtFirstPresentation(t *testing.T) {
	for _, tc := range []struct {
		initial, quality string
		fps              int
		want             string
		resend           bool
	}{
		{"av1", "original", 120, "auto", true},
		{"av1", "balanced", 120, "av1", false},
		{"h265", "eco", 60, "av1", true},
		{"h265", "original", 60, "auto", false},
		{"av1", "eco", 60, "av1", false},
	} {
		s := NewSession(Config{DeviceOS: "windows", AV1: true, Quality: tc.quality, FPSCap: tc.fps}, Callbacks{})
		s.probeCodec = tc.initial
		resend := s.releaseProbeCodec(false)
		got := s.variableVideoProfile(s.preferredCodec()).codec
		if resend != tc.resend || got != tc.want {
			t.Fatalf("probe=%s quality=%s fps=%d got=%s resend=%v", tc.initial, tc.quality, tc.fps, got, resend)
		}
	}
}
