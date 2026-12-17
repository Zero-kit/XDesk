//go:build !windows && !(darwin && cgo)

package hostagent

import (
	"context"
)

func RequestScreenKeyframe() {}

func StartScreenCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	startFFmpegCapture(ctx, track, fps, bitrateKbps)
}

func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, _ SampleWriter, _ uint32, fps int, bitrateKbps int) {
	StartScreenCapture(ctx, track, fps, bitrateKbps)
}
