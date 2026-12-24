package stream

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	ClipboardFilesOfferType   = "clipboard.files.offer"
	ClipboardFilesRequestType = "clipboard.files.request"
	maxClipboardFiles         = 32
	clipboardOfferLifetime    = 5 * time.Minute
)

var (
	errClipboardOffer = errors.New("invalid or expired file clipboard offer")
	clipboardID       = regexp.MustCompile("^[a-f0-9]{32}$")
)

type ClipboardFile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type ClipboardFileOffer struct {
	Type      string          `json:"type"`
	ID        string          `json:"offer_id"`
	Files     []ClipboardFile `json:"files"`
	TotalSize int64           `json:"total_size"`
}

type ClipboardFileRequest struct {
	Type string   `json:"type"`
	ID   string   `json:"offer_id"`
	IDs  []string `json:"file_ids"`
}

func validClipboardName(name string) bool {
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch strings.TrimRight(stem, " ") {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9", "COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		return false
	}
	return name != "" && name != "." && name != ".." && len(name) <= 255 && utf8.ValidString(name) &&
		!strings.ContainsAny(name, "/\\:*?\"<>|") && strings.TrimRight(name, ". ") == name &&
		strings.IndexFunc(name, unicode.IsControl) < 0
}

func (offer ClipboardFileOffer) Valid() bool {
	if offer.Type != ClipboardFilesOfferType || !clipboardID.MatchString(offer.ID) ||
		len(offer.Files) == 0 || len(offer.Files) > maxClipboardFiles {
		return false
	}
	seen := make(map[string]bool, len(offer.Files))
	var total int64
	for _, file := range offer.Files {
		if !clipboardID.MatchString(file.ID) || seen[file.ID] || !validClipboardName(file.Name) ||
			file.Size < 0 || file.Size > MaxTransferFileBytes-total {
			return false
		}
		seen[file.ID] = true
		total += file.Size
	}
	return total == offer.TotalSize
}

type clipboardSource struct {
	file *os.File
	info os.FileInfo
}

// ClipboardFiles retains handles to user-selected files. The wire offer contains
// display names and sizes only. Readers are released to the transfer layer on request.
type ClipboardFiles struct {
	mu      sync.Mutex
	offer   ClipboardFileOffer
	sources map[string]clipboardSource
	expires time.Time
	timer   *time.Timer
}

func newClipboardID() (string, error) {
	var id [16]byte
	_, err := rand.Read(id[:])
	return hex.EncodeToString(id[:]), err
}

func NewClipboardFiles(selectedPaths []string) (*ClipboardFiles, ClipboardFileOffer, error) {
	offer := ClipboardFileOffer{Type: ClipboardFilesOfferType}
	if len(selectedPaths) == 0 || len(selectedPaths) > maxClipboardFiles {
		return nil, offer, errClipboardOffer
	}
	var err error
	if offer.ID, err = newClipboardID(); err != nil {
		return nil, offer, err
	}
	selection := &ClipboardFiles{sources: make(map[string]clipboardSource, len(selectedPaths))}
	for _, path := range selectedPaths {
		id, err := newClipboardID()
		if err != nil {
			selection.Close()
			return nil, ClipboardFileOffer{}, err
		}
		name := filepath.Base(path)
		before, err := os.Lstat(path)
		if err != nil || !before.Mode().IsRegular() || !validClipboardName(name) ||
			before.Size() > MaxTransferFileBytes-offer.TotalSize {
			selection.Close()
			return nil, ClipboardFileOffer{}, errClipboardOffer
		}
		file, err := openClipboardSource(path)
		if err != nil {
			selection.Close()
			return nil, ClipboardFileOffer{}, err
		}
		info, err := file.Stat()
		if err != nil || !os.SameFile(before, info) || before.Size() != info.Size() {
			file.Close()
			selection.Close()
			return nil, ClipboardFileOffer{}, errClipboardOffer
		}
		selection.sources[id] = clipboardSource{file: file, info: info}
		offer.Files = append(offer.Files, ClipboardFile{ID: id, Name: name, Size: info.Size()})
		offer.TotalSize += info.Size()
	}
	selection.offer = offer
	selection.offer.Files = append([]ClipboardFile(nil), offer.Files...)
	selection.expires = time.Now().Add(clipboardOfferLifetime)
	selection.timer = time.AfterFunc(clipboardOfferLifetime, selection.Close)
	return selection, offer, nil
}

// Take validates the whole request before releasing any readers. The caller owns
// the returned readers and must close them after transfer or cancellation.
func (s *ClipboardFiles) Take(request ClipboardFileRequest, permitted bool) ([]io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !permitted || !time.Now().Before(s.expires) || request.Type != ClipboardFilesRequestType || request.ID != s.offer.ID ||
		len(request.IDs) == 0 || len(request.IDs) > len(s.sources) {
		return nil, errClipboardOffer
	}
	seen := make(map[string]bool, len(request.IDs))
	for _, id := range request.IDs {
		source, ok := s.sources[id]
		if !ok || seen[id] {
			return nil, errClipboardOffer
		}
		current, err := source.file.Stat()
		if err != nil || current.Size() != source.info.Size() || !current.ModTime().Equal(source.info.ModTime()) {
			return nil, errClipboardOffer
		}
		seen[id] = true
	}
	files := make([]io.ReadCloser, 0, len(request.IDs))
	for _, id := range request.IDs {
		source := s.sources[id]
		files = append(files, struct {
			io.Reader
			io.Closer
		}{Reader: io.LimitReader(source.file, source.info.Size()), Closer: source.file})
		delete(s.sources, id)
	}
	return files, nil
}

func (s *ClipboardFiles) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	for _, source := range s.sources {
		_ = source.file.Close()
	}
	clear(s.sources)
}
