package upload

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"xdesk/server/internal/stream"
)

func TestSourceChecksumsAndResumesOnChunkBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample")
	data := append(bytes.Repeat([]byte("x"), stream.FileChunkBytes), 1, 2, 3)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Hash(ctx); err != context.Canceled {
		t.Fatalf("ignored cancellation: %v", err)
	}
	if err := s.Hash(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int64{-1, 1, s.Size(), s.Size() + 1} {
		if s.Resume(offset) != 0 {
			t.Fatalf("accepted bad offset %d", offset)
		}
	}
	id := NewID()
	if !stream.ValidTransferID(id) {
		t.Fatal("invalid generated transfer ID")
	}
	probe := s.Probe(id, " home ")
	if probe["dir"] != "home" || probe["sha256"] != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Fatal(probe)
	}
	start, chunks, err := s.Start(id, "home", stream.FileChunkBytes)
	if err != nil || start["chunks"] != 1 || start["offset"] != int64(stream.FileChunkBytes) || start["sha256"] != probe["sha256"] {
		t.Fatal(start, err)
	}
	i, part, err := chunks.Next()
	if err != nil || i != 0 || !bytes.Equal(part, []byte{1, 2, 3}) {
		t.Fatal(i, part, err)
	}
	if _, _, err = chunks.Next(); err != io.EOF {
		t.Fatal("expected exact EOF")
	}
	if err := os.Truncate(path, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Start(id, "", 0); err != ErrChanged {
		t.Fatal("accepted file changed during probe")
	}
}

func TestSourceRejectsEmptyFilesAndDirectories(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(dir); err != ErrDirectory {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "empty")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err != ErrEmpty {
		t.Fatal(err)
	}
}
