//go:build !windows && !linux

package hostagent

func SetGamepadRumbleHandler(_ func(index int, large, small uint8)) {}

func SetGamepadNoticeHandler(_ func(msg string)) {}

func InjectGamepadState(_ int, _ uint16, _, _ uint8, _, _, _, _ int16) {}

func ReleaseGamepads() {}
