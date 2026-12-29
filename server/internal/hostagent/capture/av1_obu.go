package capture

import "xdesk/server/internal/stream"

const (
	H264 = "h264"
	HEVC = "hevc"
	AV1  = "av1"
)

func IsAV1Keyframe(data []byte) bool { return stream.IsAV1Keyframe(data) }

func av1DecoderReady(data []byte) bool { return stream.AV1DecoderReady(data) }
