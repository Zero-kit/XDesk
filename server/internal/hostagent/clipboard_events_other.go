//go:build !linux || android

package hostagent

import "context"

func clipboardEvents(context.Context, string) <-chan struct{} { return nil }
