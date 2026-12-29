package hostagent

import (
	"context"

	"xdesk/server/internal/hostagent/capture"
)

// The existing host and GPU-check entry points use the same platform binding.
type SampleWriter = capture.SampleWriter
type CodecAwareSampleWriter = capture.CodecAwareSampleWriter
type DisplayInfo = capture.DisplayInfo
type DisplayMode = capture.DisplayMode

const (
	codecAV1  = capture.AV1
	codecHEVC = capture.HEVC
	codecH264 = capture.H264
)

func StartScreenCapture(ctx context.Context, track SampleWriter, fps, bitrateKbps int) {
	capture.StartScreenCapture(withCapturePlatform(ctx, nil, nil), track, fps, bitrateKbps)
}
