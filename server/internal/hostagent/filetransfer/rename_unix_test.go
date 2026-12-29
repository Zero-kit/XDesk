//go:build linux || darwin

package filetransfer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRenameLinkFallback(t *testing.T) {
	dir := t.TempDir()
	source, target := filepath.Join(dir, "source"), filepath.Join(dir, "target")
	if err := os.WriteFile(source, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := renameWithLinkFallback(source, target, unix.ENOTSUP); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing target: %v", err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "existing" {
		t.Fatalf("target was overwritten: %q, %v", data, err)
	}
	next := filepath.Join(dir, "next")
	if err := renameWithLinkFallback(source, next, unix.EOPNOTSUPP); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(next); err != nil || string(data) != "source" {
		t.Fatalf("new target: %q, %v", data, err)
	}
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source was not removed: %v", err)
	}

	if err := renameWithLinkFallback(dir, filepath.Join(dir, "subdir"), unix.ENOSYS); !errors.Is(err, errNoReplaceUnavailable) {
		t.Fatalf("directory must not be moved by an unsafe fallback: %v", err)
	}
}
