package hostagent

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const maxTransferFileBytes = 512 * 1024 * 1024 // 512 MiB (streamed directly to disk)

type fileReceiver struct {
	mu       sync.Mutex
	id       string
	name     string
	destPath string
	tmpPath  string
	file     *os.File
	expected int
	received int
	written  int64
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

func (fr *fileReceiver) abortLocked() {
	if fr.file != nil {
		_ = fr.file.Close()
		fr.file = nil
	}
	if fr.tmpPath != "" {
		_ = os.Remove(fr.tmpPath)
		fr.tmpPath = ""
	}
	fr.id = ""
	fr.name = ""
	fr.destPath = ""
	fr.expected = 0
	fr.received = 0
	fr.written = 0
}

func (fr *fileReceiver) close() {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.abortLocked()
}

func (fr *fileReceiver) cancel(id string) {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	if id == "" || fr.id == id {
		fr.abortLocked()
	}
}

func (fr *fileReceiver) start(id, name, targetDir string, size, chunks int) error {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.abortLocked()

	if id == "" || size <= 0 || size > maxTransferFileBytes || chunks <= 0 || chunks > 32768 {
		return fmt.Errorf("文件大小超出限制（最大 512 MB）或参数无效")
	}
	var dir string
	var err error
	if cleanDir := strings.TrimSpace(targetDir); cleanDir != "" {
		dir = filepath.Clean(cleanDir)
		err = os.MkdirAll(dir, 0o755)
	} else {
		dir, err = resolveTransferDir()
	}
	if err != nil {
		return err
	}
	cleanName := sanitizeTransferFilename(name)
	dest := uniqueDestPath(dir, cleanName)
	tmp := dest + ".xdesk.part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	fr.id = id
	fr.name = cleanName
	fr.destPath = dest
	fr.tmpPath = tmp
	fr.file = f
	fr.expected = chunks
	fr.received = 0
	fr.written = 0
	return nil
}

func (fr *fileReceiver) addChunk(id string, index int, b64 string) (done bool, savedPath string, err error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		fr.mu.Lock()
		if fr.id == id {
			fr.abortLocked()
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
		fr.abortLocked()
		return true, "", fmt.Errorf("文件超过 512 MB 上限")
	}
	if _, err := fr.file.Write(raw); err != nil {
		fr.abortLocked()
		return true, "", err
	}
	fr.written += int64(len(raw))
	fr.received++
	if fr.received < fr.expected {
		return false, "", nil
	}

	dest := fr.destPath
	tmp := fr.tmpPath
	_ = fr.file.Close()
	fr.file = nil
	fr.tmpPath = ""
	fr.id = ""
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return true, "", err
	}
	return true, dest, nil
}

func (a *Agent) sendFileAck(ps *peerSession, id string, ok bool, path, errMsg string) {
	payload, _ := json.Marshal(map[string]any{
		"type":  "file.ack",
		"id":    id,
		"ok":    ok,
		"path":  path,
		"error": errMsg,
	})
	a.sendCtrlJSON(ps, payload)
}
