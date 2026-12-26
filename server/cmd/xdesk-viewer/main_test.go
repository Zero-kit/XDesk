package main

import "testing"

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
