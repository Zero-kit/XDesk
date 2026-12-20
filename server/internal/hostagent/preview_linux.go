//go:build linux

package hostagent

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os/exec"
	"time"
)

func CapturePreviewJPEG(maxWidth int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var raw []byte
	var err error
	if p, e := exec.LookPath("grim"); e == nil {
		raw, err = exec.CommandContext(ctx, p, "-t", "jpeg", "-q", "70", "-").Output()
	} else if p, e := exec.LookPath("import"); e == nil {
		raw, err = exec.CommandContext(ctx, p, "-window", "root", "jpg:-").Output()
	} else {
		return nil, fmt.Errorf("no screenshot tool available")
	}
	if err != nil || len(raw) == 0 {
		return nil, fmt.Errorf("capture preview failed: %w", err)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return encodeScaledJPEG(img, maxWidth, 65)
}
