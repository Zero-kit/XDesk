//go:build !windows && !linux && !(darwin && cgo)

package hostagent

import (
	"context"
)

func StartScreenCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	_ = refreshableFFmpeg(ctx, func(child context.Context) error {
		startFFmpegCapture(child, track, fps, bitrateKbps)
		return child.Err()
	})
}

func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, _ SampleWriter, _ uint32, fps int, bitrateKbps int) {
	StartScreenCapture(ctx, track, fps, bitrateKbps)
}
