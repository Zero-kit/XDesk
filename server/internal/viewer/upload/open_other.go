//go:build !unix

package upload

import "os"

func openLocal(path string) (*os.File, error) {
	return os.Open(path)
}
