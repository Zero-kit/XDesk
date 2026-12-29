//go:build !linux && !windows

package hostagent

import "context"

func withCapturePlatform(ctx context.Context, _ *Agent, _ *peerSession) context.Context { return ctx }
