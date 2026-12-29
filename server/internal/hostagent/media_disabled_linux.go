//go:build linux && (!cgo || android)

package hostagent

import "context"

func tryMediaX11(context.Context, SampleWriter, int, int) bool { return false }
