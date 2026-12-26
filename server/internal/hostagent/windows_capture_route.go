package hostagent

import "context"

// windowsSDRRoute is reached only after AV1 negotiation and HDR fallback.
// MFT takes NV12 without a separate cursor layer. Prefer FFmpeg when those
// features are requested, but never let them disable the last video path.
func windowsSDRRoute(ctx context.Context, nativeOnly bool) (context.Context, bool) {
	ctrl := controls(ctx)
	if !ctrl.chroma444 && !ctrl.remoteCursor {
		return ctx, false
	}
	if !nativeOnly {
		return ctx, true
	}
	ctrl.remoteCursor, ctrl.chroma444 = false, false
	return context.WithValue(ctx, captureControlKey{}, ctrl), false
}
