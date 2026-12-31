//go:build !darwin || !cgo

package privacy

import "errors"

func restoreMacAudio(privacyUndo) error { return errors.New("macOS audio unavailable") }
