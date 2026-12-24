//go:build !unix && !windows

package stream

import "os"

func newClipboardStagingDir() (string, error) {
	return os.MkdirTemp("", "xdesk-clipboard-")
}

func openClipboardSource(path string) (*os.File, error) {
	return os.Open(path)
}
