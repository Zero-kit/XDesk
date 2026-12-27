package hostagent

import (
	"testing"
	"time"
)

func TestScaledEncodeSize(t *testing.T) {
	tests := []struct {
		name     string
		w, h, br int
		wantW    int
		wantH    int
	}{
		{"4k_high_bitrate", 3840, 2160, 15000, 3840, 2160},
		{"4k_mid_bitrate_scales_to_1080p", 3840, 2160, 5000, 1920, 1080},
		{"4k_low_bitrate_scales_to_720p", 3840, 2160, 3000, 1280, 720},
		{"1080p_mid_bitrate_unchanged", 1920, 1080, 5000, 1920, 1080},
		{"1080p_low_bitrate_scales_to_720p", 1920, 1080, 3000, 1280, 720},
		{"portrait_scales_long_side", 1440, 2560, 5000, 1080, 1920},
		{"odd_dimensions_rounded_even", 1921, 1081, 15000, 1920, 1080},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotW, gotH := ScaledEncodeSize(tc.w, tc.h, tc.br)
			if gotW != tc.wantW || gotH != tc.wantH {
				t.Fatalf("ScaledEncodeSize(%d,%d,%d) = (%d,%d), want (%d,%d)",
					tc.w, tc.h, tc.br, gotW, gotH, tc.wantW, tc.wantH)
			}
		})
	}
}

func TestHostABRHysteresisAndClamping(t *testing.T) {
	abr := newHostABR(15000)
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
	if !ok || next != abrFloorKbps {
		t.Fatalf("expected congestion drop clamped to floor %d, got (%d, %v)", abrFloorKbps, next, ok)
	}
}

func TestHandoverIgnoresGCCNoiseUntilMeaningfulDrop(t *testing.T) {
	abr := newHostABR(12000)
	abr.setCeiling(35000, 12000)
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
