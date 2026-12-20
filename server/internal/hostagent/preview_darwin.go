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

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-m", "-t", "jpg", tmpPath)
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if maxWidth <= 0 {
		maxWidth = 480
	}
	// Use macOS built-in hardware-accelerated sips to downscale Retina captures in ~60ms
	// instead of decoding a 15MP JPEG in pure Go.
	sipsCtx, sipsCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer sipsCancel()
	sipsCmd := exec.CommandContext(
		sipsCtx,
		"/usr/bin/sips",
		"-Z", "480",
		"--setProperty", "format", "jpeg",
		"--setProperty", "formatOptions", "65",
		tmpPath,
	)
	if err := sipsCmd.Run(); err == nil {
		if data, rerr := os.ReadFile(tmpPath); rerr == nil && len(data) > 4 && len(data) <= 256*1024 {
			return data, nil
		}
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
