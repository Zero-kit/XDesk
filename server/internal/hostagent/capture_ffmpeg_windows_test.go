//go:build windows

package hostagent

import (
	"testing"
)

func TestRotationDegreesForDisplayOrientation(t *testing.T) {
	cases := []struct {
		orientation uint32
		want        int
	}{
		{0, 0},
		{1, 90},
		{2, 180},
		{3, 270},
		{99, 0},
	}
	for _, tc := range cases {
		if got := rotationDegreesForDisplayOrientation(tc.orientation); got != tc.want {
			t.Fatalf("rotationDegreesForDisplayOrientation(%d) = %d, want %d", tc.orientation, got, tc.want)
		}
	}
}

func TestWindowsWarmVirtualAndPhysicalDisplays(t *testing.T) {
	for _, virtual := range []bool{true, false} {
		d := winOutput{DisplayInfo: DisplayInfo{ID: 3, Width: 1920, Height: 1080, IsVirtual: virtual}, monitor: 123}
		if !canWarmWindowsOutput(d, 120, "gfxcapture+av1_nvenc", "Default") ||
			!canWarmWindowsOutput(d, 60, "ddagrab+h264_nvenc", "default") ||
			canWarmWindowsOutput(d, 60, "gfxcapture+h264_nvenc", "Winlogon") ||
			canWarmWindowsOutput(d, 60, "gfxcapture+h264_nvenc", "") ||
			canWarmWindowsOutput(d, 1, "ddagrab+h264_nvenc", "Default") ||
			canWarmWindowsOutput(d, 60, "ddagrab+hwdownload+h264_nvenc", "Default") {
			t.Fatalf("invalid policy, virtual=%v", virtual)
		}
		d.monitor = 0
		if canWarmWindowsOutput(d, 60, "gfxcapture+av1_qsv", "Default") {
			t.Fatal("unbound virtual target")
		}
	}
}
