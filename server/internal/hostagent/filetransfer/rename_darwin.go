package filetransfer

import "golang.org/x/sys/unix"

func renameNoReplace(from, to string) error {
	return renameWithLinkFallback(from, to, unix.RenameatxNp(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_EXCL))
}
