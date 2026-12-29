package encode

import (
	"slices"
	"testing"
	"time"
)

func TestAdaptiveScaleAfterRelayPromotion(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		source, want int
		retina       bool
	}{{3840, 3840, false}, {3840, 2048, true}, {1920, 0, false}, {1920, 0, true}} {
		var p ResizePlan
		w, _ := ScaledSize(tc.source, 1080, 6000)
		p.Update(now, tc.source, w, 7500, tc.retina)
		p.Update(now.Add(2*time.Second), tc.source, w, 15000, tc.retina)
		expectedRate := 0
		if tc.want > 0 {
			expectedRate = 15000
		}
		if p.long != tc.want || p.Take(now.Add(2*time.Second)) != 0 || p.Take(now.Add(3*time.Second)) != expectedRate {
			t.Fatalf("source=%d retina=%t plan=%+v", tc.source, tc.retina, p)
		}
		if tc.want != 0 {
			p.Update(now.Add(4*time.Second), tc.source, tc.want, 5000, tc.retina)
			if p.Take(now.Add(8*time.Second)) != 0 || p.Take(now.Add(15*time.Second)) != 5000 {
				t.Fatal("resize cooldown did not survive the reopen")
			}
		}
	}
	var p ResizePlan
	p.Update(now, 3840, 1920, 6500, false)
	p.Update(now.Add(time.Second), 3840, 1920, 5900, false)
	if p.Take(now.Add(time.Minute)) != 0 {
		t.Fatal("a transient spike in throughput triggered a resize")
	}
	p.Update(now, 3072, 2048, 35000, true)
	if p.long != 2880 {
		t.Fatal("lost macOS high-resolution capture limit")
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
	var retune CLIRetune
	retune.Update(now, time.Time{}, 6000, 8000, 15000)
	for step := 1; step <= 5; step++ {
		if retune.Update(now.Add(time.Duration(step)*time.Second), time.Time{}, 6000, 8000+1000*step, 15000) {
			t.Fatal("recovery kept postponing the reopen")
		}
	}
	if !retune.Update(now.Add(time.Second), time.Time{}, 6000, 4500, 15000) || retune.due != now.Add(3*time.Second) {
		t.Fatal("congestion did not supersede the pending recovery")
	}
	if !retune.Update(now.Add(2*time.Second), time.Time{}, 6000, 6000, 15000) || !retune.due.IsZero() {
		t.Fatal("transient drop was not cancelled")
	}
	args := []string{"-b:v", "6000k", "-maxrate", "6000k", "-bufsize", "12000k", "-g", "60"}
	if updated := RateArgs(args, 4500); !slices.Equal(updated, []string{"-b:v", "4500k", "-maxrate", "4500k", "-bufsize", "9000k", "-g", "60"}) || args[1] != "6000k" {
		t.Fatalf("incorrect rate arguments: %v (original %v)", updated, args)
	}
}

func TestScenePacing(t *testing.T) {
	now := time.Unix(1, 0)
	base := time.Second / 60
	var s ScenePacing
	var plan ResizePlan
	plan.Update(now, 2560, 2560, 3000, false)
	for i := range 3 {
		s.Observe(now.Add(time.Duration(i)*500*time.Millisecond), true)
		period, hold := s.Cadence(base, 2560, &plan)
		if hold != (i == 2) || (hold && period != time.Second/20) {
			t.Fatalf("window %d: period=%v hold=%v", i, period, hold)
		}
	}
	if period, hold := s.Cadence(base, 1280, &plan); hold || period != base {
		t.Fatal("must not defer an equal or larger target")
	}
	for range 5 {
		s.Observe(now.Add(1100*time.Millisecond), true)
	}
	if period, hold := s.Cadence(base, 2560, &plan); hold || period != base {
		t.Fatal("motion must release the pending resize")
	}
	if plan.Take(now.Add(4*time.Second)) != 3000 {
		t.Fatal("lost pending target")
	}
}
