//go:build !linux && !darwin && !windows

package hostagent

import "errors"

func renameNoReplace(_, _ string) error {
	return errors.ErrUnsupported
}
