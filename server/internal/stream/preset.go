// Package stream defines the shared host and viewer quality presets.
package stream

func PresetBitrate(quality string) int {
	switch quality {
	case "original":
		return 35000
	case "balanced":
		return 15000
	case "eco":
		return 5000
	}
	return 0
}

// RelayBitrateCap returns a bandwidth-saving bitrate ceiling for relayed sessions (WS / TURN).
func RelayBitrateCap(quality string) int {
	switch quality {
	case "original":
		return 12000
	case "balanced":
		return 6000
	case "eco":
		return 2500
	}
	return 0
}
