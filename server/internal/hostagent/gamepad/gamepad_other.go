//go:build !windows && !linux && !(darwin && cgo)

package gamepad

func SetRumbleHandler(_ func(index int, large, small uint8)) {}

func (*Router) OpenDevice(int) (Device, string) { return nil, "gamepad_unsupported" }

func ReleaseAll() {}
