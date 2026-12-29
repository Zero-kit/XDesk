//go:build !android

// Package screenshot prepares and saves captured frames outside the render loop.
package screenshot

import (
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"time"

	"xdesk/server/internal/stream"
)

// Save the local frame even when the clipboard is unavailable. Linux can
// copy the encoded image directly, while Windows uses the original bitmap.
func SavePNG(dir string, img *image.NRGBA, copyPNG func([]byte) bool) (string, error) {
	name := "XDesk_" + time.Now().Format("20060102_150405.000") + ".png"
	path := filepath.Join(dir, name)
	mode := os.O_WRONLY
	if copyPNG != nil {
		mode = os.O_RDWR
	}
	f, err := os.OpenFile(path, mode|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	err = png.Encode(f, img)
	var data []byte
	var readErr error
	if err == nil && copyPNG != nil {
		// Read from our own descriptor and bound the clipboard allocation.
		data, readErr = io.ReadAll(io.NewSectionReader(f, 0, stream.MaxClipboardImage+1))
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	if copyPNG != nil && (readErr != nil || len(data) == 0 || len(data) > stream.MaxClipboardImage || !copyPNG(data)) {
		return name, errors.New("clipboard unavailable")
	}
	return name, nil
}
