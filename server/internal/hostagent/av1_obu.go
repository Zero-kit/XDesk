package hostagent

import "xdesk/server/internal/stream"

const (
	codecH264 = "h264"
	codecHEVC = "hevc"
	codecAV1  = "av1"
)

func IsAV1Keyframe(data []byte) bool { return stream.IsAV1Keyframe(data) }

func av1DecoderReady(data []byte) bool { return stream.AV1DecoderReady(data) }
