package filetransfer

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestExclusiveUploadCopy(t *testing.T) {
	dir := t.TempDir()
	source, target := filepath.Join(dir, "upload.part"), filepath.Join(dir, "data.bin")
	data := []byte("verified upload")
	sha := fmt.Sprintf("%x", sha256.Sum256(data))
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := chooseDestPath(dir, "data.bin", func(path string) error {
		return copyUploadExclusive(source, path, int64(len(data)), sha)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(result); err != nil || string(got) != string(data) || result == target {
		t.Fatalf("uploaded file: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "existing" {
		t.Fatalf("existing file changed: %q (%v)", got, err)
	}
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source was not removed: %v", err)
	}
}
