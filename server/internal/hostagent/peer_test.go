package hostagent

import (
	"context"
	"sync"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/adaptation"
	"xdesk/server/internal/hostagent/capture"
)

func TestPrivacyCleanupOnLastDesktopDisconnect(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	attach := func(id string, headless bool) (*peerSlot, *peerSession) {
		slot := a.reservePeer(context.Background(), signalingEnvelope{From: id, SessionID: id})
		ctx, cancel := context.WithCancel(slot.ctx)
		ps := &peerSession{rootCtx: ctx, cancel: cancel, headless: headless}
		if !a.attachPeer(slot, ps) {
			t.Fatal("could not attach test peer")
		}
		return slot, ps
	}
	first, firstPeer := attach("first", false)
	second, _ := attach("second", false)
	terminal, _ := attach("terminal", true)
	t.Cleanup(func() { a.retirePeer(terminal) })

	// Simulate manual privacy mode without writing the test machine's gamma.
	a.privacyActive.Store(true)
	restores := 0
	a.mute = localMute{active: true, restore: func() error { restores++; return nil }}

	a.hangup(signalingEnvelope{From: first.id, SessionID: first.session})
	a.setPeerPrivacy(firstPeer, false, "stale")
	if !a.privacyActive.Load() || restores != 0 {
		t.Fatal("retired peer changed privacy while another desktop remained connected")
	}

	a.retirePeer(second)
	if a.privacyActive.Load() || restores != 1 {
		t.Fatal("last desktop disconnect did not restore local output")
	}
	if terminal.ctx.Err() != nil {
		t.Fatal("desktop cleanup disconnected the terminal")
	}
}

func TestReplacementRejectsStalePeerCallbacks(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	m := signalingEnvelope{From: "client", SessionID: "first", Type: "quic.offer"}
	old := a.reservePeer(context.Background(), m)
	m.Type = "rtc.offer"
	rtc := a.reservePeer(context.Background(), m)
	if old.ctx.Err() == nil {
		t.Fatal("superseded dial still active")
	}
	ctx, cancel := context.WithCancel(old.ctx)
	if a.attachPeer(old, &peerSession{rootCtx: ctx, cancel: cancel}) {
		t.Fatal("stale dial registered")
	}
	a.retirePeer(old)
	if rtc.ctx.Err() != nil {
		t.Fatal("old QUIC callback killed RTC")
	}
	m.SessionID = "second"
	replacement := a.reservePeer(context.Background(), m)
	m.SessionID = "first"
	a.hangup(m)
	a.retirePeer(rtc)
	if a.peers[m.From] != replacement || replacement.ctx.Err() != nil {
		t.Fatal("stale hangup closed new peer")
	}
	m.SessionID = "second"
	a.hangup(m)
	if len(a.peers) != 0 || replacement.ctx.Err() == nil {
		t.Fatal("current hangup ignored")
	}
}

func TestICEBoundToSignalingSession(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	m := signalingEnvelope{From: "client", SessionID: "1", Type: "relay.request", Payload: []byte(`{"candidate":"test"}`)}
	relay := a.reservePeer(context.Background(), m)
	a.handleRemoteICE(m)
	if len(relay.candidates) != 0 {
		t.Fatal("relay accepted ICE")
	}
	m.Type = "rtc.offer"
	rtc := a.reservePeer(context.Background(), m)
	a.handleRemoteICE(m)
	m.SessionID = "old"
	a.handleRemoteICE(m)
	if len(rtc.candidates) != 1 {
		t.Fatal("wrong early ICE count", len(rtc.candidates))
	}
	a.retirePeer(rtc)
}

func TestHandoverPreservesManualDisplayOwnership(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	attach := func(env signalingEnvelope, codec string) *peerSession {
		slot := a.reservePeer(context.Background(), env)
		ctx, cancel := context.WithCancel(slot.ctx)
		ps := &peerSession{rootCtx: ctx, cancel: cancel, targetCodec: codec}
		if !a.attachPeer(slot, ps) {
			t.Fatal("could not attach synthetic viewer")
		}
		t.Cleanup(func() { a.retirePeer(slot) })
		return ps
	}
	relay := attach(signalingEnvelope{Type: "relay.request", From: "relay", SessionID: "original"}, codecAV1)
	other := attach(signalingEnvelope{From: "other", SessionID: "unrelated"}, "")
	candidate := attach(signalingEnvelope{
		Type: "rtc.offer", From: "candidate", SessionID: "probe", Candidate: true,
		CandidatePeer: "relay", CandidateFor: "original",
	}, codecH264)
	a.extension.manual = map[uint32]*peerSession{4: relay, 5: other}
	relay.manualDisplays.Store(uint32(4), true)
	other.manualDisplays.Store(uint32(5), true)

	if a.extension.manual[4] != relay || candidate.targetCodec != codecH264 {
		t.Fatal("probe changed display ownership or lost its negotiated codec")
	}
	if !a.moveHandoverDisplays(candidate, true) || a.extension.manual[4] != candidate || a.extension.manual[5] != other {
		t.Fatal("promotion did not transfer only the originating viewer's display")
	}
	if _, ok := relay.manualDisplays.Load(uint32(4)); ok {
		t.Fatal("standby transport still advertises the transferred display as removable")
	}
	if _, ok := candidate.manualDisplays.Load(uint32(4)); !ok {
		t.Fatal("promoted transport does not advertise its display as removable")
	}
	candidate.cancel()
	if !a.moveHandoverDisplays(relay, false) || a.extension.manual[4] != relay || a.extension.manual[5] != other {
		t.Fatal("fallback did not restore display ownership")
	}
}

func TestPeerKeyframesAreIsolated(t *testing.T) {
	a, b := &peerSession{}, &peerSession{}
	a.keyframes = make(chan struct{}, 1)
	b.keyframes = make(chan struct{}, 1)
	a.requestKeyframe()
	a.requestKeyframe()
	if len(a.keyframes) != 1 || len(b.keyframes) != 0 {
		t.Fatal("request leaked across sessions")
	}
	<-a.keyframes
	a.lastKey = time.Now().Add(-2 * time.Second)
	a.requestKeyframe()
	if len(a.keyframes) != 1 {
		t.Fatal("refresh never rearmed")
	}
}

func TestVirtualDesktopCoordinates(t *testing.T) {
	for _, tc := range []struct {
		v                           float64
		offset, size, origin, total int
		want                        int32
	}{
		{0, -1920, 1920, -1920, 3840, 0}, {1, 0, 1920, -1920, 3840, 65535},
		{0, 0, 1920, -1920, 3840, 32776}, {1, -1920, 1920, -1920, 3840, 32759},
		{0.5, 0, 1080, 0, 1080, 32768},
	} {
		if got := absoluteAxis(tc.v, tc.offset, tc.size, tc.origin, tc.total); got != tc.want {
			t.Errorf("%+v got %d", tc, got)
		}
	}
}

func TestCaptureFPSFollowsSelectedMonitor(t *testing.T) {
	if capture.FPS(120, 60) != 60 || capture.FPS(120, 144) != 120 || capture.FPS(30, 1) != 30 || capture.FPS(0, 144) != 120 {
		t.Fatal("incorrect per-monitor cap")
	}
}

func TestLockOnDisconnectGracePeriod(t *testing.T) {
	origDelay := lockOnDisconnectDelay
	origLock := lockWorkstationFunc
	t.Cleanup(func() {
		lockOnDisconnectDelay = origDelay
		lockWorkstationFunc = origLock
	})
	lockOnDisconnectDelay = 80 * time.Millisecond
	locked := make(chan struct{}, 2)
	lockWorkstationFunc = func() error { locked <- struct{}{}; return nil }

	a := NewAgent(Config{DeviceID: "host", LockOnDisconnect: true})
	attach := func(id string) *peerSlot {
		slot := a.reservePeer(context.Background(), signalingEnvelope{From: id, SessionID: id})
		ctx, cancel := context.WithCancel(slot.ctx)
		if !a.attachPeer(slot, &peerSession{rootCtx: ctx, cancel: cancel}) {
			t.Fatal("attachPeer failed")
		}
		return slot
	}

	// Reconnect within grace period must cancel the pending lock.
	first := attach("first")
	a.retirePeer(first)
	second := attach("second")
	select {
	case <-locked:
		t.Fatal("lock fired despite replacement peer connecting within grace period")
	case <-time.After(140 * time.Millisecond):
	}

	// Final disconnect with no replacement must fire after the grace period.
	a.retirePeer(second)
	select {
	case <-locked:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("lock did not fire after grace period elapsed")
	}
}

func TestStandbyStopsAndResumesCaptureAndNormalizesCodec(t *testing.T) {
	if normalizeTargetCodec("") != "" || normalizeTargetCodec("auto") != "" {
		t.Fatal("auto and empty codec must normalize to empty")
	}
	if normalizeTargetCodec("h265") != codecHEVC || normalizeTargetCodec(codecH264) != codecH264 {
		t.Fatal("unexpected codec normalization")
	}

	a := NewAgent(Config{DeviceID: "host"})
	slot := a.reservePeer(context.Background(), signalingEnvelope{From: "relay", SessionID: "s1", Type: "relay.request"})
	ctx, cancel := context.WithCancel(slot.ctx)
	capCtx, capCancel := context.WithCancel(ctx)
	done := make(chan struct{})
	close(done)
	ps := &peerSession{
		rootCtx:     ctx,
		cancel:      cancel,
		relayWS:     nil,
		audioChange: make(chan struct{}, 1),
		capCancel:   capCancel,
		capDone:     done,
	}
	// Verify stopCapture cancels the active capture without clearing display prefs.
	ps.activeDisplayID = 7
	a.stopCapture(ps)
	if capCtx.Err() == nil {
		t.Fatal("stopCapture did not cancel active capture context")
	}
	if ps.capCancel != nil || ps.capDone != nil || ps.activeDisplayID != 7 {
		t.Fatal("stopCapture did not clear capture handles or unexpectedly cleared activeDisplayID")
	}
	a.retirePeer(slot)
}

func TestHandoverRejectsInvalidDesktopParent(t *testing.T) {
	for _, mode := range []string{"terminal", "workspace", "files", "missing", "cancelled", "wrong-session", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			a := NewAgent(Config{PrivacyScreen: true})
			parent := signalingEnvelope{Type: "relay.request", From: "root", SessionID: "desktop"}
			attach := func(env signalingEnvelope, headless bool) *peerSlot {
				slot := a.reservePeer(t.Context(), env)
				ctx, cancel := context.WithCancel(slot.ctx)
				ps := &peerSession{rootCtx: ctx, cancel: cancel, headless: headless}
				if !a.attachPeer(slot, ps) {
					t.Fatal("parent attach failed")
				}
				t.Cleanup(func() { a.retirePeer(slot) })
				return slot
			}
			env := signalingEnvelope{Type: "quic.offer", From: "next", SessionID: "candidate",
				Candidate: true, CandidatePeer: parent.From, CandidateFor: parent.SessionID}
			if mode != "missing" {
				root := attach(parent, mode == "files" || mode == "terminal" || mode == "workspace")
				if mode == "cancelled" {
					root.cancel()
				}
				if mode == "wrong-session" {
					env.CandidateFor = "stale"
				}
			}
			slot := a.reservePeer(t.Context(), env)
			if slot == nil {
				return
			}
			defer a.retirePeer(slot)
			if mode == "replaced" {
				attach(parent, false)
			}
			ctx, cancel := context.WithCancel(slot.ctx)
			ps := &peerSession{rootCtx: ctx, cancel: cancel}
			ps.probing.Store(true)
			if a.attachPeer(slot, ps) || ps.handoverFrom != nil || ctx.Err() == nil {
				t.Fatal("invalid candidate inherited output state or stayed active")
			}
		})
	}
}

func TestAttachProbeUsesLiveEncoderProfile(t *testing.T) {
	for _, tc := range []struct {
		name                                       string
		ceiling, applied, accepted, resizing, want int
	}{
		{"adaptive relay", 6000, 3000, 3000, 0, 3000},
		{"relay above host default", 12000, 12000, 12000, 0, 12000},
		{"rate still queued", 6000, 2500, 4000, 0, 4000},
		{"deferred resize owns the pool key", 6000, 6000, 6000, 3200, 3200},
		{"lower explicit ceiling", 2500, 6000, 6000, 0, 2500},
		{"relay still starting", 12000, 0, 0, 0, 12000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewAgent(Config{DeviceID: "host", BitrateKbps: 8000})
			parent := a.reservePeer(t.Context(), signalingEnvelope{Type: "relay.request", From: "relay", SessionID: "first"})
			defer parent.cancel()
			relay := &peerSession{rootCtx: parent.ctx, targetBitrateKbps: tc.ceiling, requestedKbps: tc.ceiling, targetFPS: 120, activeDisplayID: 1, abr: adaptation.New(tc.ceiling)}
			if tc.applied > 0 {
				relay.applied = capture.State{FPS: 120, Bitrate: tc.applied, EncoderKbps: tc.accepted, TargetKbps: tc.resizing}
			}
			if !a.attachPeer(parent, relay) {
				t.Fatal("relay rejected")
			}
			slot := a.reservePeer(t.Context(), signalingEnvelope{Type: "quic.offer", From: "probe", SessionID: "next", Candidate: true, CandidatePeer: parent.id, CandidateFor: parent.session})
			defer slot.cancel()
			probe := &peerSession{rootCtx: slot.ctx, abr: adaptation.New(8000), bitrateCh: make(chan int, 1)}
			probe.probing.Store(true)
			if !a.attachPeer(slot, probe) {
				t.Fatal("probe rejected")
			}
			ctrl := capture.Options{ABR: probe.abr, Ceiling: probe.captureCeiling}
			if got := ctrl.OpenBitrate(8000); got != tc.want || probe.targetBitrateKbps != tc.ceiling || probe.requestedKbps != 0 {
				t.Fatalf("probe opens at %d (want %d), ceiling=%d, requested=%d", got, tc.want, probe.targetBitrateKbps, probe.requestedKbps)
			}
			var pool capture.Pool
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			type opened struct {
				ctx  context.Context
				rate int
			}
			starts := make(chan opened, 3)
			run := func(child context.Context, _ SampleWriter, _ int, rate int) error {
				starts <- opened{child, rate}
				<-child.Done()
				return child.Err()
			}
			rates := make(chan int)
			refresh := make(chan struct{})
			ctrl.Display, ctrl.Refresh, ctrl.Bitrate = probe.activeDisplayID, refresh, rates
			var wg sync.WaitGroup
			defer func() { cancel(); wg.Wait() }()
			join := func(opts capture.Options, fps int) {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_ = pool.Stream(capture.WithOptions(ctx, opts), &recordingSampleWriter{}, fps, tc.want, run)
				}()
			}
			join(capture.Options{Display: 1, Ceiling: relay.captureCeiling}, 120)
			shared := gpuTestReceive(t, starts)
			join(ctrl, probe.targetFPS)
			select {
			case refresh <- struct{}{}:
			case <-ctx.Done():
				t.Fatal("probe did not join")
			}
			existing := capture.OptionsFrom(shared.ctx)
			if shared.rate != tc.want || existing.Ceiling() != tc.ceiling || len(existing.Bitrate) != 0 || len(starts) != 0 {
				t.Fatal("probe opened or retuned another encoder")
			}
			probe.probing.Store(false)
			probe.applied = capture.State{FPS: 120, Bitrate: tc.want, EncoderKbps: tc.want, Pipeline: "DXGI + D3D11 + Hardware MFT H.264"}
			enabled := true
			if a.applyVideoPreferences(probe, videoPreferences{Quality: "original", BitrateKbps: 35000, ABREnabled: &enabled}) || probe.targetBitrateKbps != 35000 || probe.requestedKbps != 35000 || probe.abr.Current() != tc.want {
				t.Fatal("direct profile did not start from the shared encoder")
			}
			next, ok := probe.abr.ObserveTelemetry(3, 0, 0, time.Now().Add(time.Second))
			if !ok || next <= tc.want {
				t.Fatal("direct ramp did not increase")
			}
			select {
			case rates <- next:
			case <-ctx.Done():
				t.Fatal("probe did not retune")
			}
			replacement := gpuTestReceive(t, starts)
			if replacement.rate != next || shared.ctx.Err() != nil || len(existing.Bitrate) != 0 || relay.abr.Current() != tc.ceiling {
				t.Fatal("direct ramp changed the relay's shared encoder")
			}
		})
	}
}
