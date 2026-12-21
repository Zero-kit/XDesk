//go:build !darwin && !linux && !windows

package hostagent

import "errors"

func startLocalPTY(cols, rows int) (ptyHandle, error) {
	return nil, errors.New("terminal_unsupported")
}
