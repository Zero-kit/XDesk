//go:build linux && (!cgo || android)

package capture

import "context"

func TryMediaX11(context.Context, SampleWriter, int, int) bool { return false }

func WaylandMediaEnabled() bool { return false }
func RunWaylandMedia(context.Context, WaylandSource, SampleWriter, int, int) error {
	return context.Canceled
}
