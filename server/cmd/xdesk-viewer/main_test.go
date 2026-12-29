package main

import (
	"testing"
	"time"
)

func TestNativeCodecPreference(t *testing.T) {
	if got := nativeCodecPreference(" AV1 ", true); got != "av1" {
		t.Fatalf("AV1-capable viewer requested %q", got)
	}
	for _, tc := range []struct{ configured, want string }{
		{" AV1 ", "auto"},
		{"av1", "auto"},
		{"H264", "h264"},
		{"h265", "h265"},
		{"", ""},
	} {
		if got := nativeCodecPreference(tc.configured, false); got != tc.want {
			t.Errorf("nativeCodecPreference(%q) = %q, want %q", tc.configured, got, tc.want)
		}
	}
}

func TestNativeDisplayHints(t *testing.T) {
	for _, tc := range []struct {
		size, hz      string
		w, h, refresh int
	}{
		{"3840x2160", "120", 3840, 2160, 120},
		{" 2560 × 1440 ", "144", 2560, 1440, 144},
		{"1920X1080", "0", 1920, 1080, 0},
		{"0x4000", "garbage", 1920, 1080, 0},
		{"99999x1", "5000", 1920, 1080, 0},
	} {
		w, h, hz := nativeDisplayHints(tc.size, tc.hz)
		if w != tc.w || h != tc.h || hz != tc.refresh {
			t.Fatalf("%s: %dx%d @ %d", tc.size, w, h, hz)
		}
	}
}

func TestAutomaticAV1StartupDoesNotWaitForSlowDriver(t *testing.T) {
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	ready, later := startAutomaticAV1Probe(func() bool { <-release; return true }, time.Millisecond)
	if ready || later == nil {
		t.Fatal("sluggish driver was not deferred")
	}
	close(release)
	if !later() {
		t.Fatal("late capability lost")
	}
	reused := make(chan bool, 1)
	go func() { reused <- later() }()
	select {
	case supported := <-reused:
		if !supported {
			t.Fatal("cached capability lost")
		}
	case <-time.After(time.Second):
		t.Fatal("second capability request blocked")
	}
}
