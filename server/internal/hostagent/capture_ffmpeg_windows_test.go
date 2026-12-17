//go:build windows

package hostagent

import "testing"

func TestBuildWindowsFFmpegCandidatesOrder(t *testing.T) {
	cands := buildWindowsFFmpegCandidates(60, 8000, true)
	if len(cands) != 13 {
		t.Fatalf("expected 13 candidates with preferHEVC=true, got %d", len(cands))
	}

	wantNames := []string{
		// Tier 1: zero-copy GPU HEVC
		"ddagrab+hevc_amf",
		"ddagrab+hevc_amf_min",
		"ddagrab+hevc_nvenc",
		"ddagrab+hevc_qsv",
		// Tier 2: zero-copy GPU H.264
		"ddagrab+h264_amf",
		"ddagrab+h264_amf_min",
		"ddagrab+h264_nvenc",
		"ddagrab+h264_qsv",
		// Tier 3: CPU hwdownload fallback
		"ddagrab+hwdownload+hevc_amf",
		"ddagrab+hwdownload+hevc_nvenc",
		"ddagrab+hwdownload+h264_amf",
		"ddagrab+hwdownload+h264_nvenc",
		"ddagrab+hwdownload+h264_mf",
	}
	for i, want := range wantNames {
		if cands[i].name != want {
			t.Fatalf("candidate[%d] = %q, want %q", i, cands[i].name, want)
		}
	}

	noHEVC := buildWindowsFFmpegCandidates(60, 8000, false)
	if len(noHEVC) != 7 {
		t.Fatalf("expected 7 candidates with preferHEVC=false, got %d", len(noHEVC))
	}
	for i, c := range noHEVC {
		if c.isHEVC {
			t.Fatalf("unexpected HEVC candidate[%d] (%q) when preferHEVC=false", i, c.name)
		}
	}
}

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
