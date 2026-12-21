package hostagent

import (
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestABRRelativeDelay(t *testing.T) {
	now := time.Unix(100, 0)
	for _, base := range []int64{20, 180} {
		a := newHostABR(10000)
		for i, rtt := range []int64{base, base, base + 80, base, base + 40} {
			if _, changed := a.ObserveTelemetry(rtt, 0, 0, now.Add(time.Duration(i)*time.Second)); changed {
				t.Fatal("steady RTT or isolated spike reduced bitrate")
			}
		}
		a.SetCeiling(10000)
		a.SetEnabled(true)
		if got, changed := a.ObserveTelemetry(base+40, 0, 0, now.Add(5*time.Second)); !changed || got != 7800 {
			t.Fatalf("expected sustained delay reduction, got %d", got)
		}
		a.SetCeiling(10000)
		if a.Current() != 7800 {
			t.Fatal("duplicate prefs reset current bitrate")
		}
		a.ObserveTelemetry(base+20, 0, 0, now.Add(8*time.Second))
		if _, ok := a.ObserveLoss(0, now.Add(9*time.Second)); ok {
			t.Fatal("loss feedback grew bitrate during queueing")
		}
		if _, ok := a.ObserveBandwidth(20000, now.Add(9*time.Second)); ok {
			t.Fatal("bandwidth feedback grew bitrate during queueing")
		}
		for i := 10; i <= 14; i++ {
			a.ObserveTelemetry(base, 0, 0, now.Add(time.Duration(i)*time.Second))
		}
		if a.Current() <= 7800 {
			t.Fatal("bitrate failed to recover")
		}
	}
}

func TestRouteChangesPreserveFPS(t *testing.T) {
	a := new(Agent)
	for _, localRelay := range []bool{false, true} {
		ps := &peerSession{abr: newHostABR(8000), targetFPS: 120, bitrateCh: make(chan int, 1), applied: captureState{FPS: 120, Pipeline: "ScreenCaptureKit + VideoToolbox"}}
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
