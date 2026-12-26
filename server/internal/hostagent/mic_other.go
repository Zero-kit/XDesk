//go:build !linux && !darwin && !windows

package hostagent

import "context"

func openVirtualMic(context.Context) micDevice { return nil }
