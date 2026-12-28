//go:build !darwin || !cgo

package hostagent

// VirtualGamepadEntitled only describes macOS IOHIDUserDevice authorization.
func VirtualGamepadEntitled() bool { return false }
