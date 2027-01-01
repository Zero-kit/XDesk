//go:build xdesk_diagnostics

package diagnostics

import "os"

func Value(name string) string { return os.Getenv(name) }
