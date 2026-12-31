package filetransfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"xdesk/server/internal/messages"
	"xdesk/server/internal/stream"
)

const (
	maxTransferFileBytes = stream.MaxTransferFileBytes
	fsChunkBytes         = stream.FileChunkBytes
)

type fileReceiver struct {
	access      fileAccess
	mu          sync.Mutex
	id          string
	name        string
	tmpPath     string
	partKey     string
	expectedSHA string
	file        *os.File
	size        int64
	received    int
	written     int64
}

func computeFileSHA256(path string) (string, error) {
	return transferSHA256(context.Background(), path)
}
func transferSHA256(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, transferReader{ctx, f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sanitizeTransferFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." {
		return "xdesk_file"
	}
	var b strings.Builder
	for _, r := range base {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			b.WriteByte('_')
		default:
			if r >= 0x20 {
				b.WriteRune(r)
			}
		}
	}
	out := strings.TrimSpace(b.String())
	if runtime.GOOS == "windows" {
		out = strings.TrimRight(out, " .")
		// Windows versions differ on device names with extensions.
		// Check the bare stem for interoperability and preserve dotfiles.
		stem, _, _ := strings.Cut(out, ".")
		stem = strings.TrimRight(stem, " ")
		if stem != "" && !filepath.IsLocal(stem) {
			out = "_" + out
		}
	}
	if out == "" {
		return "xdesk_file"
	}
	return out
}

func resolveTargetDir(targetDir, home string) string {
	if dir := strings.TrimSpace(targetDir); dir != "" {
		return filepath.Clean(dir)
	}
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil || home == "" {
			home = os.TempDir()
		}
	}
	return filepath.Join(home, "Downloads", "XDesk")
}

var errTransferNamesExhausted = errors.New("file_names_exhausted")
var activeUploadParts sync.Map

func chooseDestPath(dir, name string, claim func(string) error) (string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 0; i <= 999; i++ {
		candidate := filepath.Join(dir, name)
		if i != 0 {
			candidate = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		}
		if err := claim(candidate); err == nil {
			return candidate, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errTransferNamesExhausted
}

func validTransferSHA(sha string) bool {
	if len(sha) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(sha)
	return err == nil
}

func resumablePartPath(dir, cleanName, sha string) string {
	return filepath.Join(dir, fmt.Sprintf(".%s.%s.xdesk.part", cleanName, sha[:12]))
}

func (fr *fileReceiver) resetLocked(removePart bool) {
	if fr.file != nil {
		_ = fr.file.Close()
		fr.file = nil
	}
	if removePart && fr.tmpPath != "" {
		_ = os.Remove(fr.tmpPath)
	}
	if fr.partKey != "" {
		activeUploadParts.Delete(fr.partKey)
	}
	fr.tmpPath = ""
	fr.partKey = ""
	fr.id = ""
	fr.name = ""
	fr.expectedSHA = ""
	fr.size = 0
	fr.received = 0
	fr.written = 0
}

// Preserve the partial file for a verified resume after reconnecting.
func (fr *fileReceiver) close() {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.resetLocked(false)
}

// cancel is called on explicit user cancel: always delete partial temp file.
func (fr *fileReceiver) cancel(id string) {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	if id == "" || fr.id == id {
		scope, err := fr.access.enter(fr.tmpPath)
		if err != nil {
			fr.resetLocked(false)
			return
		}
		defer scope.close()
		fr.resetLocked(true)
	}
}

// probe checks if a partial upload exists for (name, targetDir, sha256) and returns the aligned byte offset.
func (fr *fileReceiver) probe(name, targetDir string, size int64, sha256Hex string) int64 {
	sha := strings.ToLower(strings.TrimSpace(sha256Hex))
	if !validTransferSHA(sha) || size <= 0 || size > maxTransferFileBytes {
		return 0
	}
	scope, err := fr.access.enter(targetDir)
	if err != nil {
		return 0
	}
	defer scope.close()
	dir := resolveTargetDir(targetDir, scope.home)
	cleanName := sanitizeTransferFilename(name)
	tmp := resumablePartPath(dir, cleanName, sha)
	st, err := os.Lstat(tmp)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() >= size {
		return 0
	}
	return (st.Size() / fsChunkBytes) * fsChunkBytes
}

func (fr *fileReceiver) start(id, name, targetDir string, size int64, chunks int, offset int64, sha256Hex string) error {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.resetLocked(false)

	if !stream.ValidTransferID(id) || size <= 0 || size > maxTransferFileBytes {
		return fmt.Errorf("file_invalid_size")
	}
	if offset < 0 || offset >= size || offset%fsChunkBytes != 0 {
		return fmt.Errorf("file_resume_unavailable")
	}
	if chunks != int((size-offset+fsChunkBytes-1)/fsChunkBytes) {
		return fmt.Errorf("file_invalid_size")
	}
	sha := strings.ToLower(strings.TrimSpace(sha256Hex))
	if !validTransferSHA(sha) {
		return fmt.Errorf("file_checksum")
	}
	scope, err := fr.access.enter(targetDir)
	if err != nil {
		return err
	}
	defer scope.close()
	dir := resolveTargetDir(targetDir, scope.home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	cleanName := sanitizeTransferFilename(name)
	if _, err := chooseDestPath(dir, cleanName, func(path string) error {
		_, err := os.Lstat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil
		case err == nil:
			return os.ErrExist
		default:
			return err
		}
	}); err != nil {
		return err
	}
	tmp := resumablePartPath(dir, cleanName, sha)
	partKey := strings.ToLower(tmp)
	if _, busy := activeUploadParts.LoadOrStore(partKey, struct{}{}); busy {
		return errors.New("file_upload_busy")
	}
	defer func() {
		if fr.partKey == "" {
			activeUploadParts.Delete(partKey)
		}
	}()

	var f *os.File
	if offset > 0 {
		meta, err := os.Lstat(tmp)
		if err != nil || !meta.Mode().IsRegular() {
			return errors.New("file_resume_unavailable")
		}
		f, err = os.OpenFile(tmp, os.O_RDWR, 0)
		if err != nil {
			return fmt.Errorf("file_resume_unavailable")
		}
		partial, statErr := f.Stat()
		if statErr != nil || !os.SameFile(meta, partial) || partial.Size() < offset {
			_ = f.Close()
			return fmt.Errorf("file_resume_unavailable")
		}
		if _, err = f.Seek(offset, io.SeekStart); err == nil {
			err = f.Truncate(offset)
		}
		if err != nil {
			_ = f.Close()
			return fmt.Errorf("file_resume_unavailable")
		}
	} else {
		if info, err := os.Lstat(tmp); err == nil {
			if !info.Mode().IsRegular() {
				return errors.New("file_resume_unavailable")
			}
			if err := os.Remove(tmp); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		f, err = os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
	}

	fr.id = id
	fr.name = cleanName
	fr.tmpPath = tmp
	fr.partKey = partKey
	fr.expectedSHA = sha
	fr.file = f
	fr.size = size
	fr.received = 0
	fr.written = offset
	return nil
}

func (fr *fileReceiver) addChunk(id string, index int, raw []byte) (done bool, savedPath string, err error) {
	fr.mu.Lock()
	defer fr.mu.Unlock()

	if fr.file == nil || fr.id != id {
		return false, "", nil
	}
	if index != fr.received || int64(len(raw)) != min(int64(fsChunkBytes), fr.size-fr.written) {
		fr.resetLocked(false)
		return true, "", fmt.Errorf("file_invalid_size")
	}
	scope, err := fr.access.enter(fr.tmpPath)
	if err != nil {
		fr.resetLocked(false)
		return true, "", err
	}
	defer scope.close()
	if _, err := fr.file.Write(raw); err != nil {
		fr.resetLocked(false)
		return true, "", err
	}
	fr.written += int64(len(raw))
	fr.received++
	if fr.written < fr.size {
		return false, "", nil
	}

	tmp := fr.tmpPath
	name := fr.name
	expectedSHA := fr.expectedSHA
	_ = fr.file.Close()
	fr.file = nil
	defer fr.resetLocked(false)

	gotSHA, serr := computeFileSHA256(tmp)
	if serr != nil || gotSHA != expectedSHA {
		_ = os.Remove(tmp)
		return true, "", fmt.Errorf("file_checksum")
	}

	dest, err := chooseDestPath(filepath.Dir(tmp), name, func(path string) error {
		return publishUpload(tmp, path, fr.size, expectedSHA)
	})
	if err != nil {
		_ = os.Remove(tmp)
		return true, "", err
	}
	return true, dest, nil
}

func (ps *Session) sendFileAck(id string, ok bool, path, errMsg string) {
	ps.auditFileResult("upload", ok)
	payload, _ := messages.Marshal(map[string]any{
		"type":  "file.ack",
		"id":    id,
		"ok":    ok,
		"path":  path,
		"error": errMsg,
	})
	ps.channel.Reply(payload)
}
