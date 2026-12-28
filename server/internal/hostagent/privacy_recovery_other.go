//go:build !windows && !linux && !darwin

package hostagent

import (
	"errors"
	"os/exec"
)

func detachPrivacyRecovery(*exec.Cmd) {}

func lockPrivacyRecovery() (func(), error) {
	return nil, errors.New("privacy recovery is unavailable on this platform")
}

func restoreWindowsPrivacyAudio(string) error {
	return errors.New("Windows audio output is unavailable on this platform")
}
