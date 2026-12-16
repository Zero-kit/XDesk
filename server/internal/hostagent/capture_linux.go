//go:build !windows && !(darwin && cgo)

package hostagent

import (
	"context"

	"github.com/pion/webrtc/v4"
)

func RequestScreenKeyframe() {}

func StartScreenCapture(ctx context.Context, track *webrtc.TrackLocalStaticSample, fps int, bitrateKbps int) {
	startFFmpegCapture(ctx, track, fps, bitrateKbps)
}

func StartScreenCaptureOnDisplay(ctx context.Context, track *webrtc.TrackLocalStaticSample, _ *webrtc.TrackLocalStaticSample, _ uint32, fps int, bitrateKbps int) {
	StartScreenCapture(ctx, track, fps, bitrateKbps)
}
