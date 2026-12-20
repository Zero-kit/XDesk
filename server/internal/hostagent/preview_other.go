//go:build !darwin && !windows && !linux

package hostagent

import "fmt"

func CapturePreviewJPEG(_ int) ([]byte, error) {
	return nil, fmt.Errorf("unsupported platform")
}
