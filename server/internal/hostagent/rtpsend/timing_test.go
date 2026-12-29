package rtpsend

import (
	"testing"
	"time"
)

func TestMediaClockResumesWithoutBacklog(t *testing.T) {
	base := time.Unix(42, 0)
	v := NewClock(90000)
	if v.Advance(base) != 0 || v.Advance(base.Add(time.Second)) != 90000 || v.Advance(base.Add(time.Second+time.Second/60)) != 1499 {
		t.Fatal("idle frame did not advance by its true duration")
	}
	for i := 2; i <= 60; i++ {
		v.Advance(base.Add(time.Second + time.Duration(i)*time.Second/60))
	}
	if v.ticks != 180000 {
		t.Fatal("cumulative rounding error", v.ticks)
	}
	a := NewClock(48000)
	if a.Advance(base) != 0 || a.Advance(base) != 960 || a.Advance(base.Add(time.Second)) != 47040 {
		t.Fatal("Opus packet clock failed")
	}
}

func TestRTCMediaClockIgnoresSamplesBeforeOrigin(t *testing.T) {
	start := time.Unix(42, 0)
	v := NewClock(90000)
	v.Advance(start)
	if step := v.Advance(start.Add(-time.Millisecond)); step != 1 {
		t.Fatalf("earlier timestamp moved clock by %d ticks", step)
	}
	if step := v.Advance(start.Add(20 * time.Millisecond)); step != 1799 || v.ticks != 1800 {
		t.Fatalf("clock failed to recover from an earlier timestamp: delta=%d now=%d", step, v.ticks)
	}
}

func TestRTCAudioClockLimitsLeadAndLag(t *testing.T) {
	base := time.Unix(42, 0)
	a := NewClock(48000)
	a.Advance(base)
	for range 4 {
		if step := a.Advance(base); step != 960 {
			t.Fatalf("expected a 20 ms increment within the burst window, got %d", step)
		}
	}
	if step := a.Advance(base); step != 1 {
		t.Fatalf("audio advanced by %d despite reaching the lead limit", step)
	}
	if step := a.Advance(base.Add(time.Second)); step != 48000-3841 {
		t.Fatalf("audio did not catch up after an idle gap: %d", step)
	}
}

func TestRTCPaceBudget(t *testing.T) {
	for _, tc := range []struct {
		size, kbps int
		key        bool
		want       time.Duration
	}{
		{10000, 5000, false, 8 * time.Millisecond},
		{10000, 20000, false, 2 * time.Millisecond},
		{300000, 2000, true, 20 * time.Millisecond},
		{300000, 2000, false, 10 * time.Millisecond},
		{500, 0, false, 0},
	} {
		if got := PaceSpan(tc.size, tc.kbps, tc.key); got != tc.want {
			t.Fatalf("span %s, want %s", got, tc.want)
		}
	}
}
