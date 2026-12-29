//go:build linux && (!cgo || !xdesk_media || android)

package hostagent

import "context"

func tryMediaX11(context.Context, SampleWriter, int, int) bool { return false }
