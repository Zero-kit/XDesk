//go:build !darwin || !cgo

package hostagent

func RunWithDisplayEvents(run func()) { run() }
