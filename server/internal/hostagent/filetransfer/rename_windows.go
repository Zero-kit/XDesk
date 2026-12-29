package filetransfer

import (
	"io/fs"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func renameNoReplace(from, to string) error {
	src, err := movePath(from)
	if err != nil {
		return err
	}
	dst, err := movePath(to)
	if err != nil {
		return err
	}
	err = windows.MoveFile(src, dst)
	if err == windows.ERROR_ALREADY_EXISTS || err == windows.ERROR_FILE_EXISTS {
		return fs.ErrExist
	}
	return err
}

func movePath(path string) (*uint16, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(full, `\\?\`) && !strings.HasPrefix(full, `\\.\`) {
		if network, ok := strings.CutPrefix(full, `\\`); ok {
			full = `\\?\UNC\` + network
		} else {
			full = `\\?\` + full
		}
	}
	return windows.UTF16PtrFromString(full)
}
