//go:build !windows && !linux && !(darwin && cgo)

package hostagent

func SetGamepadRumbleHandler(_ func(index int, large, small uint8)) {}

func (*Agent) openGamepad(*peerSession, int) (hostPad, string) { return nil, "gamepad_unsupported" }

func ReleaseGamepads() {}
