package adaptation

import (
	"testing"
	"time"
)

func TestHostABRRTTGapPreservesGrowthCooldown(t *testing.T) {
	abr := New(15000)
	now := time.Unix(1000, 0)
	abr.excessDelay(25, now)
	abr.holdGrowthUntil = now.Add(12 * time.Second)
	if delay := abr.excessDelay(80, now.Add(6*time.Second)); delay != 0 {
		t.Fatalf("stale RTT baseline gave %d ms of excess delay", delay)
	}
	if !abr.holdGrowthUntil.Equal(now.Add(12 * time.Second)) {
		t.Fatal("an RTT gap cleared the congestion cooldown")
	}
	abr.resetFeedback()
	if !abr.holdGrowthUntil.IsZero() {
		t.Fatal("full feedback reset did not clear the cooldown")
	}
}

func TestHostABRHysteresisAndClamping(t *testing.T) {
	abr := New(15000)
	t0 := time.Unix(1000, 0)

	// Small fluctuation (<15%) should not trigger a change.
	if _, ok := abr.ObserveBandwidth(16000, t0); ok {
		t.Fatalf("expected no change for small fluctuation")
	}

	// Bandwidth drop to 8000 kbps (effective 7040) should step down immediately.
	next, ok := abr.ObserveBandwidth(8000, t0)
	if !ok || next != 7040 {
		t.Fatalf("expected drop to 7040, got (%d, %v)", next, ok)
	}

	// Within drop cooldown, further drops are suppressed.
	if _, ok := abr.ObserveBandwidth(4000, t0.Add(500*time.Millisecond)); ok {
		t.Fatalf("expected cooldown suppression")
	}

	// After recovery cooldown, ramp up conservatively halfway toward target.
	next, ok = abr.ObserveBandwidth(20000, t0.Add(4*time.Second))
	if !ok || next <= 7040 || next >= 15000 {
		t.Fatalf("expected conservative ramp-up between 7040 and 15000, got (%d, %v)", next, ok)
	}

	// Congestion drop respects floor.
	abr.SetCeiling(2000)
	t1 := t0.Add(10 * time.Second)
	next, ok = abr.OnCongestionDrop(t1)
	if !ok || next != 1500 {
		t.Fatalf("expected congestion drop to 1500, got (%d, %v)", next, ok)
	}
	next, ok = abr.OnCongestionDrop(t1.Add(2 * time.Second))
	if !ok || next != FloorKbps {
		t.Fatalf("expected congestion drop clamped to floor %d, got (%d, %v)", FloorKbps, next, ok)
	}
}

func TestHandoverIgnoresGCCNoiseUntilMeaningfulDrop(t *testing.T) {
	abr := New(12000)
	abr.SetCeilingFrom(35000, 12000)
	now := time.Now().Add(time.Second)
	// 12000 kbps estimates include 12% of headroom. That is still inside
	// the ordinary 15% hysteresis for an encoder already running at 12000.
	if _, ok := abr.ObserveBandwidth(12000, now); ok {
		t.Fatal("noise should not reduce the encoder rate")
	}
	if got, ok := abr.ObserveTelemetry(8, 0, 0, now); !ok || got != 15000 {
		t.Fatalf("minor GCC fluctuation cancelled the handover ramp: %d", got)
	}
	if got, ok := abr.ObserveBandwidth(10000, now); !ok || got != 8800 {
		t.Fatalf("meaningful GCC drop was ignored: %d", got)
	}
	if _, ok := abr.ObserveTelemetry(8, 0, 0, now.Add(time.Second)); ok || abr.Current() != 8800 {
		t.Fatal("ramp survived a meaningful bandwidth reduction")
	}
}

func TestHostABRStableEstimatorLimitsOrdinaryRecovery(t *testing.T) {
	t0 := time.Unix(1000, 0)
	for _, useLoss := range []bool{true, false} {
		a := New(15000)
		a.ObserveBandwidth(5000, t0)
		for i := 1; i <= 12; i++ {
			now := t0.Add(time.Duration(i) * time.Second)
			a.ObserveBandwidth(5000, now)
			if useLoss {
				a.ObserveLoss(0, now)
			} else {
				a.ObserveTelemetry(10, 0, 0, now)
			}
			if rate := a.Current(); rate != 4400 {
				t.Fatalf("loss=%t t=%d: bypassed fresh estimate at %d", useLoss, i, rate)
			}
		}
		if next, ok := a.ObserveLoss(0, t0.Add(16*time.Second)); !ok || next <= 4400 {
			t.Fatal("expired feedback blocked recovery")
		}
	}
	a := New(15000)
	a.ObserveBandwidth(5000, t0)
	a.ObserveBandwidth(5000, t0.Add(40*time.Millisecond))
	if _, ok := a.ObserveLoss(0, t0.Add(abrRecoverCooldown)); !ok {
		t.Fatal("one estimator burst blocked recovery")
	}
}

func TestHostABRSenderLimitedCanProbe(t *testing.T) {
	a := New(15000)
	t0 := time.Unix(1000, 0)
	a.OnCongestionDrop(t0)
	for i := 1; i <= 4; i++ {
		before := a.Current()
		now := t0.Add(time.Duration(i) * abrRecoverCooldown)
		a.ObserveBandwidth(before, now.Add(-time.Second))
		a.ObserveBandwidth(before, now)
		if next, ok := a.ObserveLoss(0, now); !ok || next <= before || next > before*102/100 {
			t.Fatalf("expected small probe from %d, got %d", before, next)
		}
	}
	before := a.Current()
	if next, ok := a.ObserveBandwidth(30000, t0.Add(15*time.Second)); !ok || next <= before {
		t.Fatal("better estimate did not lift the limit")
	}
}

func TestHostABRCongestionImmediatelyAfterRecovery(t *testing.T) {
	t0 := time.Unix(1000, 0)
	for _, kind := range []string{"gcc", "queue", "telemetry"} {
		a := New(15000)
		a.OnCongestionDrop(t0)
		now := t0.Add(abrRecoverCooldown)
		before, ok := a.ObserveLoss(0, now)
		if !ok {
			t.Fatal("missing increase")
		}
		var next int
		switch kind {
		case "gcc":
			next, ok = a.ObserveBandwidth(7000, now.Add(time.Millisecond))
		case "queue":
			next, ok = a.OnCongestionDrop(now.Add(time.Millisecond))
		case "telemetry":
			a.ObserveTelemetry(10, 0, 3, now.Add(time.Millisecond))
			next, ok = a.ObserveTelemetry(10, 0, 3, now.Add(time.Second))
		}
		if !ok || next >= before {
			t.Fatalf("%s drop was masked by a recent increase", kind)
		}
		if _, ok = a.OnCongestionDrop(now.Add(1200 * time.Millisecond)); ok {
			t.Fatalf("%s repeated drop bypassed cooldown", kind)
		}
	}
}

func TestABRRelativeDelay(t *testing.T) {
	now := time.Unix(100, 0)
	for _, base := range []int64{20, 180} {
		a := New(10000)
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

func TestToggleDiscardsFeedback(t *testing.T) {
	c := New(5000)
	t0 := time.Unix(1000, 0)
	c.ObserveBandwidth(2500, t0)
	c.ObserveBandwidth(2500, t0.Add(time.Second))
	c.SetEnabled(false)
	c.SetEnabled(true)
	if !c.latest.at.IsZero() || !c.lastDrop.IsZero() {
		t.Fatal("ABR toggle retained prior feedback")
	}
}

// Replay receiver feedback independently from RTP reassembly. A stable long
// path must not trigger a cut, but persistent queueing and loss must.
func TestJitterLossAndRecovery(t *testing.T) {
	const ceiling = 12000
	c := New(ceiling)
	start := time.Unix(1000, 0)
	for second := 0; second < 7200; second++ {
		phase := second % 120
		loss := 0.0
		rtt := int64(100 + second%9 - 4)
		switch {
		case phase < 10:
		case phase < 20:
			loss = 1
		case phase < 24:
			loss = 5
		case phase < 28:
			rtt += 50
		}
		c.ObserveTelemetry(rtt, loss, 0, start.Add(time.Duration(second)*time.Second))
		rate := c.Current()
		if rate < FloorKbps || rate > ceiling {
			t.Fatalf("second %d out of range: %d", second, rate)
		}
		if (phase == 19 || phase == 119) && rate != ceiling {
			t.Fatalf("second %d: expected recovery or stable rate, got %d", second, rate)
		}
		if phase == 27 && rate >= ceiling/2 {
			t.Fatalf("second %d: insufficient congestion response: %d", second, rate)
		}
	}
}

func TestHostABRSingleLoopTelemetryAndToggle(t *testing.T) {
	abr := New(12000)
	now := time.Now()

	abr.ObserveTelemetry(50, 0, 0, now.Add(-time.Second))
	// Single bad sample should not immediately drop (requires 2-second streak).
	if _, ok := abr.ObserveTelemetry(180, 0, 0, now); ok {
		t.Fatalf("expected no drop on first bad sample")
	}
	next, ok := abr.ObserveTelemetry(180, 0, 0, now.Add(1*time.Second))
	if !ok || next >= 12000 {
		t.Fatalf("expected bitrate drop on sustained RTT growth, got next=%d ok=%v", next, ok)
	}

	// Disabling ABR restores ceiling bitrate and suppresses further telemetry adjustments.
	restored, ok := abr.SetEnabled(false)
	if !ok || restored != 12000 {
		t.Fatalf("expected ceiling restore to 12000 when disabling ABR, got %d ok=%v", restored, ok)
	}
	if _, ok := abr.ObserveTelemetry(250, 10, 5, now.Add(5*time.Second)); ok {
		t.Fatalf("expected no ABR adjustment while disabled")
	}
}
