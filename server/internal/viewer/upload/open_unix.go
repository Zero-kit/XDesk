//go:build unix

package upload

import (
	"os"

	"golang.org/x/sys/unix"
)

func openLocal(path string) (*os.File, error) {
	// Opening a FIFO must not wait for a writer before f.Stat can reject it.
	return os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
}
