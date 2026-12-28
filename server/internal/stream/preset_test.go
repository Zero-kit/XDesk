package stream

import "testing"

func TestQualityPresetBitrates(t *testing.T) {
	for _, quality := range []string{"eco", "balanced", "original"} {
		if PresetBitrate(quality) == 0 || RelayBitrateCap(quality) == 0 {
			t.Fatalf("missing bitrate for %q", quality)
		}
	}
	if PresetBitrate("unknown") != 0 || RelayBitrateCap("unknown") != 0 {
		t.Fatal("an unknown preset must not assign a bitrate")
	}
}
