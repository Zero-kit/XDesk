// Package stream defines the shared host and viewer quality presets.
package stream

// CanonicalQuality accepts the preset IDs used by previous Android clients.
func CanonicalQuality(quality string) string {
	switch quality {
	case "low":
		return "eco"
	case "high":
		return "original"
	default:
		return quality
	}
}

func PresetBitrate(quality string) int {
	return qualityKbps[CanonicalQuality(quality)].direct
}

// RelayBitrateCap returns the bitrate ceiling for relayed sessions (WS / TURN).
func RelayBitrateCap(quality string) int {
	return qualityKbps[CanonicalQuality(quality)].relay
}
