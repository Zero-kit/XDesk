//go:build linux || darwin

package filetransfer

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func renameWithLinkFallback(from, to string, renameErr error) error {
	switch {
	case renameErr == nil:
		return nil
	case !exclusiveRenameUnsupported(renameErr):
		return renameErr
	}
	source, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if !source.Mode().IsRegular() {
		return errNoReplaceUnavailable
	}
	if err := os.Link(from, to); err != nil {
		if exclusiveRenameUnsupported(err) || errors.Is(err, unix.EPERM) {
			return errNoReplaceUnavailable
		}
		return err
	}
	// Link has already claimed the name. If unlink fails, keep both names
	// rather than risk removing a destination changed by another process.
	return os.Remove(from)
}

func exclusiveRenameUnsupported(err error) bool {
	return errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) ||
		errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP)
}
