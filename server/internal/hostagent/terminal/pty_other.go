//go:build !darwin && !linux && !windows

package terminal

import "errors"

func startLocalPTY(cols, rows int, _ bool) (ptyHandle, error) {
	return nil, errors.New("terminal_unsupported")
}
