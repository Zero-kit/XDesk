//go:build linux && (!cgo || android)

package hostagent

import "context"

func tryMediaX11(context.Context, SampleWriter, int, int) bool { return false }

func waylandMediaEnabled() bool { return false }
func runWaylandMedia(context.Context, *waylandPortal, SampleWriter, int, int) error {
	return context.Canceled
}
