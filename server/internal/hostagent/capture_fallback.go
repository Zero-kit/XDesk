//go:build !windows && !linux && !(darwin && cgo)

package hostagent

import (
	"context"
)

func StartScreenCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	_ = refreshableFFmpeg(ctx, bitrateKbps, func(child context.Context, bitrateKbps int) error {
		startFFmpegCapture(child, track, fps, bitrateKbps)
		return child.Err()
	})
}

func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, _ SampleWriter, _ uint32, fps int, bitrateKbps int) {
	StartScreenCapture(ctx, track, fps, bitrateKbps)
}
