//go:build windows

package hostagent

import "testing"

func TestBuildWindowsFFmpegCandidatesOrder(t *testing.T) {
	cands := buildWindowsFFmpegCandidates(60, 8000, true)
	if len(cands) != 12 {
		t.Fatalf("expected 12 candidates with preferHEVC=true, got %d", len(cands))
	}

	wantNames := []string{
		// Tier 1: zero-copy GPU HEVC
		"ddagrab+hevc_amf",
		"ddagrab+hevc_amf_min",
		"ddagrab+hevc_nvenc",
		"ddagrab+hevc_qsv",
		// Tier 2: zero-copy GPU H.264
		"ddagrab+h264_amf",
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
	if len(noHEVC) != 6 {
		t.Fatalf("expected 6 candidates with preferHEVC=false, got %d", len(noHEVC))
	}
	for i, c := range noHEVC {
		if c.isHEVC {
			t.Fatalf("unexpected HEVC candidate[%d] (%q) when preferHEVC=false", i, c.name)
		}
	}
}
