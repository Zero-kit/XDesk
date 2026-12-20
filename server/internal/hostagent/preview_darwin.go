//go:build darwin

package hostagent

import (
	"context"
	"image/jpeg"
	"os"
	"os/exec"
	"time"
)

func CapturePreviewJPEG(maxWidth int) ([]byte, error) {
	tmp, err := os.CreateTemp("", "xdesk-preview-*.jpg")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-m", "-t", "jpg", tmpPath)
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	f, err := os.Open(tmpPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		return nil, err
	}
	return encodeScaledJPEG(img, maxWidth, 65)
}
