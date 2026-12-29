//go:build !unix

package viewer

import "os"

func openLocalUpload(path string) (*os.File, error) {
	return os.Open(path)
}
