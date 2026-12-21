// Package stream defines the shared host and viewer quality presets.
package stream

func PresetBitrate(quality string) int {
	return qualityKbps[quality].direct
}

// RelayBitrateCap returns the bitrate ceiling for relayed sessions (WS / TURN).
func RelayBitrateCap(quality string) int {
	return qualityKbps[quality].relay
}
