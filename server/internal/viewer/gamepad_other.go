//go:build android || (!windows && ((!darwin && !linux) || !cgo))

package viewer

func (s *Session) gamepadLoop() {}

func SetNativeGamepadRumble(_ int, _, _ uint8) {}
