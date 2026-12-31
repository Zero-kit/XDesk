package stream

// CursorCacheSize must match the ordered cursor.image protocol on both peers.
const CursorCacheSize = 64

// Maximum encoded video access unit, excluding transport framing.
const MaxVideoFrameSize = 32 << 20

// Binary WebSocket relay message kinds and the video header's flag byte.
const (
	RelayVideo       = 0x01
	RelayAudio       = 0x02
	RelayControl     = 0x03
	RelayInput       = 0x04
	RelayVideoHeader = 6

	RelayFlagKeyframe = 0x01
	RelayFlagHEVC     = 0x02
	RelayFlagAV1      = 0x04
	RelayFlagHDR10    = 0x08
)
