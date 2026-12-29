//go:build !windows

package hostagent

import "context"

func setWatchedVirtualDisplay(ctx context.Context, enabled bool, w, h, hz int) uint32 {
	if enabled && ctx.Err() != nil {
		return 0
	}
	return SetVirtualDisplay(enabled, w, h, hz)
}

func createExtension(ctx context.Context, w, h, hz int) (uint32, string) {
	if ctx.Err() != nil {
		return 0, "extend_failed"
	}
	return SetVirtualDisplay(true, w, h, hz), "extend_failed"
}
