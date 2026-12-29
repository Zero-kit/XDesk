package hostagent

import (
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"xdesk/server/internal/hostagent/adaptation"
	"xdesk/server/internal/hostagent/capture"
)

func TestRouteChangesPreserveFPS(t *testing.T) {
	a := new(Agent)
	for _, localRelay := range []bool{false, true} {
		ps := &peerSession{abr: adaptation.New(8000), targetFPS: 120, bitrateCh: make(chan int, 1), applied: capture.State{FPS: 120, Pipeline: "ScreenCaptureKit + VideoToolbox"}}
		pair := &webrtc.ICECandidatePair{Local: &webrtc.ICECandidate{Typ: webrtc.ICECandidateTypeHost}, Remote: &webrtc.ICECandidate{Typ: webrtc.ICECandidateTypeHost}}
		relay := pair.Remote
		if localRelay {
			relay = pair.Local
		}
		prefs := []byte(`{"type":"stream.prefs","quality":"balanced","fps_cap":120,"bitrate_kbps":15000,"abr_enabled":true}`)
		check := func(want int) {
			t.Helper()
			if ps.applied.Bitrate != want || ps.abr.Current() != want || ps.targetFPS != 120 || ps.applied.FPS != 120 {
				t.Fatalf("want %d at 120 FPS, got %+v (ABR %d)", want, ps.applied, ps.abr.Current())
			}
		}
		if localRelay {
			a.handleControlPacket(ps, prefs)
			check(15000)
		}
		relay.Typ = webrtc.ICECandidateTypeRelay
		a.selectedPairChanged(ps, pair)
		a.handleControlPacket(ps, prefs)
		check(6000)
		for _, rtt := range []string{"20", "90", "90"} {
			a.handleControlPacket(ps, []byte(`{"type":"abr.telemetry","rtt_ms":`+rtt+`}`))
		}
		check(3600)
		a.handleControlPacket(ps, prefs)
		check(3600)
		a.handleControlPacket(ps, []byte(`{"type":"stream.prefs","abr_enabled":false}`))
		check(6000)
		relay.Typ = webrtc.ICECandidateTypeHost
		a.selectedPairChanged(ps, pair)
		check(15000)
	}
}

func TestHostABRPathFeedbackLifetime(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{abr: adaptation.New(5000), requestedKbps: 5000, targetBitrateKbps: 5000, targetQuality: "balanced"}
	pair := &webrtc.ICECandidatePair{Local: &webrtc.ICECandidate{Typ: webrtc.ICECandidateTypeHost, Port: 4501}, Remote: &webrtc.ICECandidate{Typ: webrtc.ICECandidateTypeHost, Port: 4502}}
	t0 := time.Unix(1000, 0)
	ps.abr.ObserveBandwidth(3200, t0)
	ps.abr.ObserveBandwidth(3200, t0.Add(time.Second))
	rate := ps.abr.Current()
	a.selectedPairChanged(ps, pair)
	a.selectedPairChanged(ps, pair)
	if _, ok := ps.abr.ObserveLoss(0, t0.Add(3*time.Second)); ok {
		t.Fatal("first or repeated notification cleared valid feedback")
	}
	pair.Remote.Port++
	a.selectedPairChanged(ps, pair)
	if ps.abr.Current() != rate {
		t.Fatal("equal-cap path change reset live encoder rate")
	}
	if _, ok := ps.abr.ObserveLoss(0, t0.Add(3*time.Second)); !ok {
		t.Fatal("new path inherited old estimate")
	}
}
