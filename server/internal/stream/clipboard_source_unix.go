//go:build unix

package stream

import (
	"os"

	"golang.org/x/sys/unix"
)

func newClipboardStagingDir() (string, error) {
	return os.MkdirTemp("", "xdesk-clipboard-")
}

func openClipboardSource(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
