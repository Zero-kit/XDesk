package hostagent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"

	"fmt"
	"io"
	"os"
	"path/filepath"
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
	mu          sync.Mutex
	id          string
	name        string
	destPath    string
	tmpPath     string
	expectedSHA string
	file        *os.File
	expected    int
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
	if out == "" {
		return "xdesk_file"
	}
	return out
}

func resolveTransferDir() (string, error) {
	home := activeUserHomeDir()
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil || home == "" {
			home = os.TempDir()
		}
	}
	dir := filepath.Join(home, "Downloads", "XDesk")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func resolveTargetDir(targetDir string) (string, error) {
	if cleanDir := strings.TrimSpace(targetDir); cleanDir != "" {
		dir := filepath.Clean(cleanDir)
		return dir, os.MkdirAll(dir, 0o755)
	}
	return resolveTransferDir()
}

func uniqueDestPath(dir, name string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	candidate := filepath.Join(dir, name)
	for i := 1; i < 1000; i++ {
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
		candidate = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
	}
	return candidate
}

func resumablePartPath(dir, cleanName, sha256Hex string) string {
	sha := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(sha) >= 12 {
		return filepath.Join(dir, fmt.Sprintf(".%s.%s.xdesk.part", cleanName, sha[:12]))
	}
	return filepath.Join(dir, cleanName+".xdesk.part")
}

func (fr *fileReceiver) resetLocked(removePart bool) {
	if fr.file != nil {
		_ = fr.file.Close()
		fr.file = nil
	}
	if removePart && fr.tmpPath != "" {
		_ = os.Remove(fr.tmpPath)
	}
	fr.tmpPath = ""
	fr.id = ""
	fr.name = ""
	fr.destPath = ""
	fr.expectedSHA = ""
	fr.expected = 0
	fr.received = 0
	fr.written = 0
}

// close is called on peer disconnect: preserve resumable .xdesk.part files when SHA-256 is known.
func (fr *fileReceiver) close() {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	removePart := fr.expectedSHA == ""
	fr.resetLocked(removePart)
}

// cancel is called on explicit user cancel: always delete partial temp file.
func (fr *fileReceiver) cancel(id string) {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	if id == "" || fr.id == id {
		fr.resetLocked(true)
	}
}

// probe checks if a partial upload exists for (name, targetDir, sha256) and returns the aligned byte offset.
func (fr *fileReceiver) probe(name, targetDir string, size int64, sha256Hex string) int64 {
	sha := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(sha) < 12 || size <= 0 || size > maxTransferFileBytes {
		return 0
	}
	dir, err := resolveTargetDir(targetDir)
	if err != nil {
		return 0
	}
	cleanName := sanitizeTransferFilename(name)
	tmp := resumablePartPath(dir, cleanName, sha)
	st, err := os.Stat(tmp)
	if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() >= size {
		return 0
	}
	return (st.Size() / fsChunkBytes) * fsChunkBytes
}

func (fr *fileReceiver) start(id, name, targetDir string, size int64, chunks int, offset int64, sha256Hex string) error {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.resetLocked(fr.expectedSHA == "")

	if id == "" || size <= 0 || size > maxTransferFileBytes || chunks <= 0 || chunks > 32768 {
		return fmt.Errorf("file_invalid_size")
	}
	if offset < 0 || offset >= size {
		return fmt.Errorf("file_resume_unavailable")
	}
	dir, err := resolveTargetDir(targetDir)
	if err != nil {
		return err
	}
	cleanName := sanitizeTransferFilename(name)
	dest := uniqueDestPath(dir, cleanName)
	sha := strings.ToLower(strings.TrimSpace(sha256Hex))
	var tmp string
	if len(sha) >= 12 {
		tmp = resumablePartPath(dir, cleanName, sha)
	} else {
		tmp = dest + ".xdesk.part"
	}

	var f *os.File
	if offset > 0 {
		if len(sha) < 12 {
			return fmt.Errorf("file_resume_unavailable")
		}
		f, err = os.OpenFile(tmp, os.O_RDWR, 0)
		if err != nil {
			return fmt.Errorf("file_resume_unavailable")
		}
		partial, statErr := f.Stat()
		if statErr != nil || !partial.Mode().IsRegular() || partial.Size() < offset {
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
		f, err = os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
	}

	fr.id = id
	fr.name = cleanName
	fr.destPath = dest
	fr.tmpPath = tmp
	fr.expectedSHA = sha
	fr.file = f
	fr.expected = chunks
	fr.received = 0
	fr.written = offset
	return nil
}

func (fr *fileReceiver) addChunk(id string, index int, b64 string) (done bool, savedPath string, err error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		fr.mu.Lock()
		if fr.id == id {
			fr.resetLocked(false)
		}
		fr.mu.Unlock()
		return true, "", err
	}
	return fr.addChunkRaw(id, index, raw)
}

func (fr *fileReceiver) addChunkRaw(id string, index int, raw []byte) (done bool, savedPath string, err error) {
	fr.mu.Lock()
	defer fr.mu.Unlock()

	if fr.file == nil || fr.id != id || index != fr.received {
		return false, "", nil
	}
	if fr.written+int64(len(raw)) > maxTransferFileBytes {
		fr.resetLocked(true)
		return true, "", fmt.Errorf("file_too_large")
	}
	if _, err := fr.file.Write(raw); err != nil {
		fr.resetLocked(false)
		return true, "", err
	}
	fr.written += int64(len(raw))
	fr.received++
	if fr.received < fr.expected {
		return false, "", nil
	}

	dest := fr.destPath
	tmp := fr.tmpPath
	expectedSHA := fr.expectedSHA
	_ = fr.file.Close()
	fr.file = nil
	fr.tmpPath = ""
	fr.id = ""
	fr.expectedSHA = ""

	if expectedSHA != "" {
		gotSHA, serr := computeFileSHA256(tmp)
		if serr != nil || !strings.EqualFold(gotSHA, expectedSHA) {
			_ = os.Remove(tmp)
			return true, "", fmt.Errorf("file_checksum")
		}
	}

	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return true, "", err
	}
	return true, dest, nil
}

func (a *Agent) sendFileAck(ps *peerSession, id string, ok bool, path, errMsg string) {
	a.auditFileResult(ps, "upload", ok)
	payload, _ := messages.Marshal(map[string]any{
		"type":  "file.ack",
		"id":    id,
		"ok":    ok,
		"path":  path,
		"error": errMsg,
	})
	a.sendCtrlJSON(ps, payload)
}
