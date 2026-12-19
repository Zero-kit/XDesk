//go:build !windows

package hostagent

func InjectGamepadState(_ int, _ uint16, _, _ uint8, _, _, _, _ int16) {}

func ReleaseGamepads() {}
