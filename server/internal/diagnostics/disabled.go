//go:build !xdesk_diagnostics

// Package diagnostics isolates streaming experiments from distributed builds.
package diagnostics

// Value is constant in ordinary builds so the linker can discard diagnostic flags.
func Value(string) string { return "" }
