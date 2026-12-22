package stream

import "testing"

func TestLegacyQualityPresets(t *testing.T) {
	for alias, canonical := range map[string]string{"low": "eco", "high": "original"} {
		if CanonicalQuality(alias) != canonical ||
			PresetBitrate(alias) != PresetBitrate(canonical) ||
			RelayBitrateCap(alias) != RelayBitrateCap(canonical) ||
			PresetBitrate(alias) == 0 || RelayBitrateCap(alias) == 0 {
			t.Fatalf("legacy quality %q does not match %q", alias, canonical)
		}
	}
	if PresetBitrate("unknown") != 0 || RelayBitrateCap("unknown") != 0 {
		t.Fatal("an unknown preset must not assign a bitrate")
	}
}
