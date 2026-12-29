//go:build !windows && !linux && !(darwin && cgo)

package microphone

import "context"

func openVirtualMic(context.Context) micDevice { return nil }
