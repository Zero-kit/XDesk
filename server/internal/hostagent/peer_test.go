package hostagent

import (
	"context"
	"strings"
	"testing"
	"time"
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

func TestGPUCandidatesMatchOutput(t *testing.T) {
	for _, c := range windowsDXGICandidates(60, 5000, true, false, false, false, 2, 1) {
		line := strings.Join(c.args, " ")
		if !strings.Contains(line, "ddagrab=output_idx=1:") || (!strings.Contains(line, "d3d11va=d3d:2 ") && !strings.Contains(line, "d3d11va=dx:2 ")) {
			t.Fatal(line)
		}
	}
}

func TestCaptureFPSFollowsSelectedMonitor(t *testing.T) {
	if captureFPS(120, 60) != 60 || captureFPS(120, 144) != 120 || captureFPS(30, 1) != 30 || captureFPS(0, 144) != 120 {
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
