package hostagent

import (
	"context"
	"testing"

	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/stream"
)

func TestGamepadSequenceWrapAndOrdering(t *testing.T) {
	var ps peerSession
	ps.gamepadMu.Lock()
	defer ps.gamepadMu.Unlock()
	const last = ^uint32(0)
	for _, tc := range []struct {
		slot int
		seq  uint32
		want bool
	}{
		{0, 0, false},
		{0, last - 1, true}, {0, last, true}, {0, last, false},
		{0, 0, false}, {0, 1, true}, // Zero stays reserved on wrap.
		{0, last, false}, {0, 1, false}, {0, 2, true},
		{1, 0, false}, {1, 1, true}, // Each controller has its own watermark.
	} {
		if got := ps.acceptGamepad(tc.slot, tc.seq); got != tc.want {
			t.Fatalf("slot %d sequence %d accepted=%t, want %t", tc.slot, tc.seq, got, tc.want)
		}
	}
}

func TestGamepadResetOrdersAllSlots(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{rootCtx: context.Background(), gamepadSeq: [4]uint32{7, 9, 0, 0}}
	a.handleControlPacket(ps, []byte(`{"type":"gamepad.reset","gamepad_seq":8}`))
	if ps.gamepadSeq != [4]uint32{8, 9, 8, 8} {
		t.Fatalf("reset must cover unseen slots and keep newer reports: %v", ps.gamepadSeq)
	}
	ps.gamepadMu.Lock()
	defer ps.gamepadMu.Unlock()
	for i := range ps.gamepadSeq {
		if ps.acceptGamepad(i, 7) || ps.acceptGamepad(i, 8) || !ps.acceptGamepad(i, 10) {
			t.Fatalf("reset failed to fence delayed input for slot %d", i)
		}
	}
}

func TestGamepadWireReleaseRejectsDelayedInput(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{rootCtx: context.Background()}
	report := func(buttons uint16, seq uint32) {
		pkt := stream.GamepadState{Index: 1, Buttons: buttons}.Encode(seq)
		ps.handleInputPacket(pkt[:])
	}
	truncated := stream.GamepadState{Index: 1, Buttons: 1}.Encode(9)
	ps.handleInputPacket(truncated[:14])
	report(1, 0)
	if ps.activeGamepads.Load() != 0 {
		t.Fatal("accepted an unsequenced report on a new connection")
	}
	report(1, 10)
	if ps.activeGamepads.Load() != 2 || ps.gamepadSeq[1] != 10 {
		t.Fatal("missed sequenced button down")
	}
	report(0, 11)
	report(1, 10)
	report(1, 0)
	if ps.activeGamepads.Load() != 0 {
		t.Fatal("delayed input restored released button")
	}
	report(1, 12)
	a.handleControlPacket(ps, []byte(`{"type":"gamepad.reset","gamepad_seq":11}`))
	a.handleControlPacket(ps, []byte(`{"type":"gamepad.reset"}`))
	if ps.activeGamepads.Load() != 2 {
		t.Fatal("stale reset cleared a newer button down")
	}
	a.handleControlPacket(ps, []byte(`{"type":"gamepad.reset","gamepad_seq":13}`))
	report(1, 12)
	if ps.activeGamepads.Load() != 0 {
		t.Fatal("old report survived a sequenced reset")
	}
	report(1, 14)
	ps.resetGamepads()
	if ps.activeGamepads.Load() != 0 {
		t.Fatal("local shutdown failed to release gamepad")
	}
}

func TestStreamVideoLimitAcrossRoutes(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{
		rootCtx: context.Background(), targetFPS: 30, abr: newHostABR(8000),
		bitrateCh: make(chan int, 1), applied: captureState{FPS: 30, Pipeline: "ScreenCaptureKit + VideoToolbox"},
	}
	pair := &webrtc.ICECandidatePair{Local: &webrtc.ICECandidate{Typ: webrtc.ICECandidateTypeHost}, Remote: &webrtc.ICECandidate{Typ: webrtc.ICECandidateTypeHost}}
	check := func(target, applied int) {
		t.Helper()
		if ps.applied.FPS != 30 || ps.targetFPS != 30 || ps.targetQuality != "balanced" || ps.targetBitrateKbps != target || ps.abr.Current() != applied || ps.applied.Bitrate != applied {
			t.Fatalf("want balanced at 30 FPS, ceiling=%d, applied=%d; got target=%d ABR=%d state=%+v", target, applied, ps.targetBitrateKbps, ps.abr.Current(), ps.applied)
		}
		select {
		case got := <-ps.bitrateCh:
			if got != applied {
				t.Fatalf("encoder received %d, want %d", got, applied)
			}
		default:
			t.Fatal("missing encoder update")
		}
	}
	a.handleControlPacket(ps, []byte(`{"type":"stream.prefs","quality":"balanced","fps_cap":30,"bitrate_kbps":15000,"video_limit_kbps":10000}`))
	check(10000, 10000)
	pair.Remote.Typ = webrtc.ICECandidateTypeRelay
	a.selectedPairChanged(ps, pair)
	check(6000, 6000)
	pair.Remote.Typ = webrtc.ICECandidateTypeHost
	a.selectedPairChanged(ps, pair)
	check(10000, 10000)

	// Clients may already have applied the limit to bitrate_kbps.
	prefs := []byte(`{"type":"stream.prefs","quality":"balanced","fps_cap":30,"bitrate_kbps":5000,"video_limit_kbps":5000}`)
	a.handleControlPacket(ps, prefs)
	check(5000, 5000)
	pair.Remote.Typ = webrtc.ICECandidateTypeRelay
	a.selectedPairChanged(ps, pair)
	for _, rtt := range []string{"20", "90", "90"} {
		a.handleControlPacket(ps, []byte(`{"type":"abr.telemetry","rtt_ms":`+rtt+`}`))
	}
	check(5000, 3000)
	a.handleControlPacket(ps, prefs)
	if ps.abr.Current() != 3000 {
		t.Fatal("repeated preference reset ABR")
	}
	a.handleControlPacket(ps, []byte(`{"type":"stream.prefs","abr_enabled":false}`))
	check(5000, 5000)
	a.handleControlPacket(ps, []byte(`{"type":"stream.prefs","quality":"balanced","fps_cap":30,"bitrate_kbps":15000,"video_limit_kbps":0}`))
	check(6000, 6000)
	pair.Remote.Typ = webrtc.ICECandidateTypeHost
	a.selectedPairChanged(ps, pair)
	check(15000, 15000)
}

func TestBackgroundKeepsRequested30FPSAndBandwidthLimit(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{
		rootCtx: context.Background(), background: true, targetFPS: 120,
		abr: newHostABR(8000), bitrateCh: make(chan int, 1),
		applied: captureState{FPS: backgroundFPS, Pipeline: "DXGI + D3D11 + Hardware MFT H.264"},
	}
	a.handleControlPacket(ps, []byte(`{"type":"stream.prefs","quality":"eco","fps_cap":30,"bitrate_kbps":5000,"video_limit_kbps":500}`))
	if ps.targetFPS != 30 || ps.applied.FPS != 1 || captureFPS(ps.targetFPS, 120) != 30 {
		t.Fatalf("expected 30 FPS after resume and 1 FPS in background, got %d and %d", ps.targetFPS, ps.applied.FPS)
	}
	if ps.targetBitrateKbps != abrFloorKbps || ps.applied.Bitrate != abrFloorKbps || ps.targetQuality != "eco" {
		t.Fatalf("out-of-range video limit invalidated preset: %+v", ps.applied)
	}
}

func TestGamepadOnReliableChannel(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{rootCtx: context.Background()}
	down := stream.GamepadState{Index: 2, Buttons: 2}.Encode(2)
	raw := down[:]
	ps.headless = true
	a.handleControlPacket(ps, raw)
	ps.headless = false
	ps.probing.Store(true)
	a.handleControlPacket(ps, raw)
	ps.probing.Store(false)
	ps.standby.Store(true)
	a.handleControlPacket(ps, raw)
	ps.standby.Store(false)
	if ps.gamepadSeq[2] != 0 || ps.activeGamepads.Load() != 0 {
		t.Fatal("input bypassed the session's input policy")
	}
	a.handleControlPacket(ps, raw)
	if ps.gamepadSeq[2] != 2 || ps.activeGamepads.Load() != 4 {
		t.Fatal("ctrl-reliable silently dropped a fallback button press")
	}
	up := stream.GamepadState{Index: 2}.Encode(3)
	ps.handleInputPacket(up[:])
	a.handleControlPacket(ps, raw)
	if ps.gamepadSeq[2] != 3 || ps.activeGamepads.Load() != 0 {
		t.Fatal("a delayed reliable packet overwrote newer realtime input")
	}
}
