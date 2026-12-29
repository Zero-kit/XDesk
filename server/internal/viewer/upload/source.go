// Package upload keeps one local descriptor from checksum through the final
// chunk. Transport selection, remote acknowledgements and UI stay in viewer.
package upload

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"xdesk/server/internal/stream"
)

var (
	ErrDirectory  = errors.New("cannot upload a directory")
	ErrNotRegular = errors.New("not a regular file")
	ErrEmpty      = errors.New("empty file")
	ErrLimit      = errors.New("file size exceeds transfer limit")
	ErrChanged    = errors.New("upload source changed")
)

func NewID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "f_" + hex.EncodeToString(b[:])
}

type Source struct {
	file   *os.File
	info   os.FileInfo
	digest string
}

func Open(path string) (*Source, error) {
	f, err := openLocal(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		switch {
		case info.IsDir():
			err = ErrDirectory
		case !info.Mode().IsRegular():
			err = ErrNotRegular
		case info.Size() <= 0:
			err = ErrEmpty
		case info.Size() > stream.MaxTransferFileBytes:
			err = ErrLimit
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return &Source{file: f, info: info}, nil
}

func (s *Source) Close() error { return s.file.Close() }
func (s *Source) Size() int64  { return s.info.Size() }
func (s *Source) Name() string { return s.info.Name() }

func (s *Source) Hash(ctx context.Context) error {
	hash := sha256.New()
	size := s.Size()
	reader := io.NewSectionReader(s.file, 0, size)
	buffer := make([]byte, min(size, 256<<10))
	for size > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(reader, buffer[:min(int64(len(buffer)), size)])
		if err != nil {
			return err
		}
		_, _ = hash.Write(buffer[:n])
		size -= int64(n)
	}
	s.digest = hex.EncodeToString(hash.Sum(nil))
	return nil
}

func (s *Source) metadata(kind, id, dir string) map[string]any {
	msg := map[string]any{"type": kind, "id": id, "name": s.Name(), "size": s.Size(), "sha256": s.digest}
	if dir = strings.TrimSpace(dir); dir != "" {
		msg["dir"] = dir
	}
	return msg
}

func (s *Source) Probe(id, dir string) map[string]any { return s.metadata("file.probe", id, dir) }

// Resume permits only complete, aligned chunks short of the end of the file.
func (s *Source) Resume(offset int64) int64 {
	if offset > 0 && offset < s.Size() && offset%stream.FileChunkBytes == 0 {
		return offset
	}
	return 0
}

type Chunks struct {
	reader    *io.SectionReader
	buf       []byte
	remaining int64
	index     int
}

func (s *Source) Start(id, dir string, offset int64) (map[string]any, *Chunks, error) {
	current, err := s.file.Stat()
	if err != nil || current.Size() != s.Size() || !current.ModTime().Equal(s.info.ModTime()) || s.digest == "" {
		return nil, nil, ErrChanged
	}
	offset = s.Resume(offset)
	remaining := s.Size() - offset
	msg := s.metadata("file.start", id, dir)
	msg["offset"] = offset
	msg["chunks"] = int((remaining + stream.FileChunkBytes - 1) / stream.FileChunkBytes)
	return msg, &Chunks{reader: io.NewSectionReader(s.file, offset, remaining), remaining: remaining, buf: make([]byte, min(remaining, stream.FileChunkBytes))}, nil
}

// Next starts numbering at zero for the resumed range.
func (c *Chunks) Next() (index int, data []byte, err error) {
	if c.remaining == 0 {
		return 0, nil, io.EOF
	}
	n, err := io.ReadFull(c.reader, c.buf[:min(c.remaining, int64(len(c.buf)))])
	if err != nil {
		return 0, nil, err
	}
	c.remaining -= int64(n)
	c.index++
	return c.index - 1, c.buf[:n], nil
}
