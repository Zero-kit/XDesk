package hostagent

import "testing"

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
