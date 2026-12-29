package filetransfer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
)

var errNoReplaceUnavailable = errors.New("this volume does not support a rename without overwriting")

func publishUpload(from, to string, size int64, expectedSHA string) error {
	err := renameNoReplace(from, to)
	if !errors.Is(err, errNoReplaceUnavailable) {
		return err
	}
	return copyUploadExclusive(from, to, size, expectedSHA)
}

// Only uploads use this fallback. Exclusive creation protects any existing
// file on volumes that cannot publish by rename or hard link. The destination
// becomes visible during the copy, so success is acknowledged only after sync.
func copyUploadExclusive(from, to string, size int64, expectedSHA string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	dest, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(dest, hash), io.LimitReader(source, size))
	if err == nil && (written != size || hex.EncodeToString(hash.Sum(nil)) != expectedSHA) {
		err = errors.New("upload checksum verification failed")
	}
	if err == nil {
		err = dest.Sync()
	}
	if closeErr := dest.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		// Only the open handle identified our file. Another process may now
		// own the name, so do not unlink it by pathname on this error path.
		return fmt.Errorf("upload incomplete at %q: %w", to, err)
	}
	if err := os.Remove(from); err != nil {
		log.Printf("[host] remove completed upload temporary file: %v", err)
	}
	return nil
}
