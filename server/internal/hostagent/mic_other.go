//go:build !windows && !linux && !(darwin && cgo)

package hostagent

import "context"

func openVirtualMic(context.Context) micDevice { return nil }
