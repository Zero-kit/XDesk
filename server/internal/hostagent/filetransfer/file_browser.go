package filetransfer

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"xdesk/server/internal/messages"
	"xdesk/server/internal/stream"
)

type remoteFSEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
}

type remoteEntryOrder struct {
	items []remoteFSEntry
	keys  []string
}

func (o remoteEntryOrder) Len() int { return len(o.items) }

func (o remoteEntryOrder) Less(i, j int) bool {
	if o.items[i].IsDir != o.items[j].IsDir {
		return o.items[i].IsDir
	}
	if o.keys == nil || o.keys[i] == o.keys[j] {
		return o.items[i].Name < o.items[j].Name
	}
	return o.keys[i] < o.keys[j]
}

func (o remoteEntryOrder) Swap(i, j int) {
	o.items[i], o.items[j] = o.items[j], o.items[i]
	if o.keys != nil {
		o.keys[i], o.keys[j] = o.keys[j], o.keys[i]
	}
}

func sortRemoteEntries(items []remoteFSEntry) {
	if len(items) < 2 {
		return
	}
	// Fold each name once. Already-lowercase listings need no extra key array.
	var keys []string
	for i := range items {
		key := strings.ToLower(items[i].Name)
		if keys == nil {
			if key == items[i].Name {
				continue
			}
			keys = make([]string, len(items))
			for j := range items[:i] {
				keys[j] = items[j].Name
			}
		}
		keys[i] = key
	}
	sort.Sort(remoteEntryOrder{items: items, keys: keys})
}

// Limit concurrent remote file/folder downloads so repeated large directory zips cannot exhaust /tmp.
var fsGetSem = make(chan struct{}, 2)

func (ps *Session) handleFSList(reqPath string) {
	scope, ok := ps.beginFS(reqPath, "fs.list.res")
	if !ok {
		return
	}
	defer scope.close()
	reqPath = strings.TrimSpace(reqPath)
	if reqPath == "" {
		if home := scope.home; home != "" {
			reqPath = home
		} else if home, err := os.UserHomeDir(); err == nil && home != "" {
			reqPath = home
		} else {
			reqPath = "."
		}
	}

	if runtime.GOOS == "windows" && (reqPath == "/" || reqPath == "\\") {
		drives, err := listWindowsDrives()
		if err != nil {
			payload, _ := messages.Marshal(map[string]any{"type": "fs.list.res", "path": "/", "error": err.Error()})
			ps.channel.Reply(payload)
			return
		}
		payload, _ := json.Marshal(map[string]any{
			"type":    "fs.list.res",
			"path":    "/",
			"parent":  "",
			"entries": drives,
		})
		ps.channel.Reply(payload)
		return
	}

	cleanPath := filepath.Clean(reqPath)
	entries, err := os.ReadDir(cleanPath)
	if err != nil {
		payload, _ := messages.Marshal(map[string]any{
			"type":  "fs.list.res",
			"path":  cleanPath,
			"error": err.Error(),
		})
		ps.channel.Reply(payload)
		return
	}

	items := make([]remoteFSEntry, 0, len(entries))
	for _, de := range entries {
		info, ierr := de.Info()
		if ierr != nil {
			continue
		}
		items = append(items, remoteFSEntry{
			Name:    de.Name(),
			Path:    filepath.Join(cleanPath, de.Name()),
			IsDir:   de.IsDir(),
			Size:    info.Size(),
			ModTime: info.ModTime().Unix(),
		})
	}
	sortRemoteEntries(items)

	parent := filepath.Dir(cleanPath)
	if parent == cleanPath {
		if runtime.GOOS == "windows" {
			parent = "/"
		} else {
			parent = ""
		}
	}

	payload, _ := json.Marshal(map[string]any{
		"type":    "fs.list.res",
		"path":    cleanPath,
		"parent":  parent,
		"entries": items,
	})
	ps.channel.Reply(payload)
}

type transferReader struct {
	ctx context.Context
	src io.Reader
}

func (r transferReader) Read(dst []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(dst)
}

func zipDirToTempFile(ctx context.Context, srcDir, tempDir string, maxBytes int64) (string, int64, error) {
	name, size, err := writeDirectoryZIP(ctx, srcDir, tempDir, maxBytes, true)
	if errors.Is(err, errStoredZIPTooLarge) {
		// An unusual compressed file can still benefit from deflate. Give
		// directories near the transfer limit the same chance as before.
		return writeDirectoryZIP(ctx, srcDir, tempDir, maxBytes, false)
	}
	return name, size, err
}

var errStoredZIPTooLarge = errors.New("stored zip exceeded the transfer limit")

func writeDirectoryZIP(ctx context.Context, srcDir, tempDir string, maxBytes int64, storeCompressed bool) (string, int64, error) {
	tmp, err := os.CreateTemp(tempDir, "xdesk-dir-*.zip")
	if err != nil {
		return "", 0, err
	}
	tmpPath := tmp.Name()
	zw := zip.NewWriter(tmp)
	baseName := filepath.Base(srcDir)
	var totalRaw int64
	var stored bool

	walkErr := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil || rel == "." {
			return nil
		}
		zipName := filepath.ToSlash(filepath.Join(baseName, rel))
		if d.IsDir() {
			_, err = zw.Create(zipName + "/")
			return err
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		totalRaw += info.Size()
		if totalRaw > maxBytes*2 {
			return fmt.Errorf("folder_too_large")
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = zipName
		hdr.Method = zip.Deflate
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		if storeCompressed && info.Size() >= 64<<10 && alreadyCompressed(f, filepath.Ext(path)) {
			hdr.Method = zip.Store
			stored = true
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(w, transferReader{ctx, f})
		return copyErr
	})

	closeErr := zw.Close()
	_ = tmp.Close()
	if walkErr != nil {
		_ = os.Remove(tmpPath)
		return "", 0, walkErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", 0, closeErr
	}
	fi, err := os.Stat(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, err
	}
	if fi.Size() > maxBytes {
		_ = os.Remove(tmpPath)
		if stored {
			return "", 0, errStoredZIPTooLarge
		}
		return "", 0, fmt.Errorf("zip_too_large")
	}
	return tmpPath, fi.Size(), nil
}

var compressedMediaTypes = map[string]string{
	".zip": "application/zip", ".jar": "application/zip", ".apk": "application/zip",
	".docx": "application/zip", ".xlsx": "application/zip", ".pptx": "application/zip",
	".png": "image/png", ".jpeg": "image/jpeg", ".jpg": "image/jpeg", ".webp": "image/webp",
	".gz": "application/x-gzip", ".tgz": "application/x-gzip",
	".mp4": "video/mp4", ".webm": "video/webm", ".mkv": "video/webm", ".mp3": "audio/mpeg",
}

// Match the extension and detected content. Unknown and renamed files keep
// deflate. Only the formats absent from net/http need explicit signatures.
func alreadyCompressed(f *os.File, ext string) bool {
	ext = strings.ToLower(ext)
	if mime, ok := compressedMediaTypes[ext]; ok {
		var header [512]byte
		n, _ := f.ReadAt(header[:], 0)
		return http.DetectContentType(header[:n]) == mime
	}
	var magic string
	switch ext {
	case ".7z":
		magic = "7z\xbc\xaf\x27\x1c"
	case ".xz":
		magic = "\xfd7zXZ\x00"
	case ".zst":
		magic = "\x28\xb5\x2f\xfd"
	default:
		return false
	}
	var header [8]byte
	n, _ := f.ReadAt(header[:len(magic)], 0)
	return bytes.Equal(header[:n], []byte(magic))
}

type fsDownload struct {
	cancel  context.CancelFunc
	limiter *rate.Limiter
}

// Called under fsCancelMu or before publication. Apply the new rate at
// command time, even while the sender is waiting for channel capacity.
func (d *fsDownload) setRate(bytesPerSecond int) {
	if bytesPerSecond <= 0 {
		d.limiter = nil
		return
	}
	target := rate.Limit(max(64*1024, bytesPerSecond))
	if d.limiter == nil {
		d.limiter = rate.NewLimiter(target, fsChunkBytes)
	} else {
		d.limiter.SetLimit(target)
	}
}

func (ps *Session) registerFSGet(id string, rate int) (context.Context, func()) {
	parent := ps.rootCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	download := &fsDownload{cancel: cancel}
	download.setRate(rate)
	ps.fsCancelMu.Lock()
	if ps.fsDownloads == nil {
		ps.fsDownloads = make(map[string]*fsDownload)
	}
	if old := ps.fsDownloads[id]; old != nil {
		old.cancel()
	}
	ps.fsDownloads[id] = download
	ps.fsCancelMu.Unlock()
	return ctx, func() {
		ps.fsCancelMu.Lock()
		if ps.fsDownloads[id] == download {
			delete(ps.fsDownloads, id)
		}
		ps.fsCancelMu.Unlock()
		cancel()
	}
}

func (ps *Session) cancelFSGet(id string) {
	ps.fsCancelMu.Lock()
	if download := ps.fsDownloads[id]; download != nil {
		download.cancel()
		delete(ps.fsDownloads, id)
	}
	ps.fsCancelMu.Unlock()
}

func waitForDownload(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func (ps *Session) handleFSGet(dlCtx context.Context, id, filePath string, reqOffset int64) {
	select {
	case fsGetSem <- struct{}{}:
		defer func() { <-fsGetSem }()
	case <-dlCtx.Done():
		return
	}

	completed := false
	defer func() {
		if !completed && dlCtx.Err() != nil {
			ps.channel.Audit("files.download.interrupted")
			return
		}
		ps.auditFileResult("download", completed)
	}()
	sendErr := func(msg string, args ...string) {
		payload, _ := messages.Marshal(map[string]any{
			"type":  "fs.file.ack",
			"id":    id,
			"ok":    false,
			"error": msg, "error_args": args,
		})
		ps.channel.Send(dlCtx, payload, false)
	}
	if !stream.ValidTransferID(id) {
		sendErr("file_invalid_size")
		return
	}
	if strings.TrimSpace(filePath) == "" {
		sendErr("path_missing")
		return
	}
	scope, err := ps.fileRecv.access.enter(filePath)
	if err != nil {
		sendErr(err.Error())
		return
	}
	defer scope.close()
	dlCtx, stop := scope.watch(dlCtx)
	defer stop()
	filePath = filepath.Clean(strings.TrimSpace(filePath))
	info, err := os.Stat(filePath)
	if err != nil {
		sendErr("file_stat_failed", err.Error())
		return
	}
	targetPath := filePath
	sendName := info.Name()
	size := info.Size()
	isDir := info.IsDir()
	if isDir {
		tempDir := ""
		if scope.home != "" {
			tempDir = filepath.Join(scope.home, "AppData", "Local", "Temp")
			if err := os.MkdirAll(tempDir, 0700); err != nil {
				sendErr("zip_failed", err.Error())
				return
			}
		}
		tmpZip, zipSize, zerr := zipDirToTempFile(dlCtx, filePath, tempDir, maxTransferFileBytes)
		if zerr != nil {
			if zerr.Error() == "folder_too_large" || zerr.Error() == "zip_too_large" {
				sendErr(zerr.Error())
			} else {
				sendErr("zip_failed", zerr.Error())
			}
			return
		}
		defer os.Remove(tmpZip)
		targetPath = tmpZip
		sendName = info.Name() + ".zip"
		size = zipSize
	}
	if size <= 0 {
		sendErr("file_empty")
		return
	}
	if size > maxTransferFileBytes {
		sendErr("file_too_large")
		return
	}
	shaDigest, err := transferSHA256(dlCtx, targetPath)
	if dlCtx.Err() != nil {
		return
	}

	if err != nil {
		sendErr("file_read_failed", err.Error())
		return
	}
	offset := reqOffset
	if isDir || offset < 0 || offset >= size || offset%fsChunkBytes != 0 {
		offset = 0
	}

	f, err := os.Open(targetPath)
	if err != nil {
		sendErr("file_open_failed", err.Error())
		return
	}
	defer f.Close()

	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			offset = 0
			_, _ = f.Seek(0, io.SeekStart)
		}
	}

	remaining := size - offset
	chunks := int((remaining + fsChunkBytes - 1) / fsChunkBytes)
	startMsg, _ := json.Marshal(map[string]any{
		"type":   "fs.file.start",
		"id":     id,
		"name":   sendName,
		"size":   size,
		"chunks": chunks,
		"offset": offset,
		"sha256": shaDigest,
	})
	if !ps.channel.Send(dlCtx, startMsg, false) {
		return
	}

	// Backpressure may change while waiting for tokens. Avoid spending
	// credit on a blocked channel or crowding out control messages.
	waitReady := func() bool {
		for !ps.channel.Ready() {
			if !waitForDownload(dlCtx, 10*time.Millisecond) {
				return false
			}
		}
		return dlCtx.Err() == nil
	}
	buf := make([]byte, fsChunkBytes)
	for idx := 0; idx < chunks; idx++ {
		if !waitReady() {
			return
		}
		n, readErr := io.ReadFull(f, buf[:min(int64(len(buf)), remaining)])
		if readErr != nil {
			sendErr("file_read_failed", readErr.Error())
			return
		}
		ps.fsCancelMu.Lock()
		var limiter *rate.Limiter
		if download := ps.fsDownloads[id]; download != nil {
			limiter = download.limiter
		}
		ps.fsCancelMu.Unlock()
		if limiter != nil && (limiter.WaitN(dlCtx, n) != nil || !waitReady()) {
			return
		}
		frame := stream.EncodeFileChunk(stream.FileChunkDownload, id, idx, buf[:n])
		if !ps.channel.Send(dlCtx, frame, true) {
			return
		}
		remaining -= int64(n)
		if remaining == 0 {
			break
		}
		if limiter == nil && idx%8 == 7 && !waitForDownload(dlCtx, 2*time.Millisecond) {
			return
		}
	}
	completed = remaining == 0
}

func (ps *Session) auditFileResult(operation string, succeeded bool) {
	outcome := ".failed"
	if succeeded {
		outcome = ".ok"
	}
	ps.channel.Audit("files." + operation + outcome)
}

func isRootPath(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." || clean == "/" || clean == "\\" {
		return true
	}
	return filepath.Dir(clean) == clean
}

func (ps *Session) handleFSMkdir(dir, name string) {
	scope, ok := ps.beginFS(dir, "fs.mkdir.res")
	if !ok {
		return
	}
	defer scope.close()
	dir = strings.TrimSpace(dir)
	cleanName := sanitizeTransferFilename(name)
	if dir == "" || cleanName == "" || cleanName == "." || cleanName == ".." {
		payload, _ := messages.Marshal(map[string]any{
			"type":  "fs.mkdir.res",
			"ok":    false,
			"error": "folder_invalid",
		})
		ps.channel.Reply(payload)
		return
	}
	target := filepath.Join(filepath.Clean(dir), cleanName)
	err := os.MkdirAll(target, 0o755)
	res := map[string]any{
		"type": "fs.mkdir.res",
		"ok":   err == nil,
		"path": target,
	}
	if err != nil {
		res["error"] = err.Error()
	}
	payload, _ := json.Marshal(res)
	ps.channel.Reply(payload)
}

func (ps *Session) handleFSDelete(reqPath string) {
	scope, ok := ps.beginFS(reqPath, "fs.op.res")
	if !ok {
		return
	}
	defer scope.close()
	clean := filepath.Clean(strings.TrimSpace(reqPath))
	if isRootPath(clean) {
		ps.auditFileResult("delete", false)
		payload, _ := messages.Marshal(map[string]any{
			"type":  "fs.op.res",
			"ok":    false,
			"error": "delete_root",
		})
		ps.channel.Reply(payload)
		return
	}
	err := os.RemoveAll(clean)
	ps.auditFileResult("delete", err == nil)
	res := map[string]any{"type": "fs.op.res", "ok": err == nil}
	if err != nil {
		res["error"] = err.Error()
	}
	payload, _ := json.Marshal(res)
	ps.channel.Reply(payload)
}

func (ps *Session) handleFSRename(reqPath, newName string) {
	scope, ok := ps.beginFS(reqPath, "fs.op.res")
	if !ok {
		return
	}
	defer scope.close()
	clean := filepath.Clean(strings.TrimSpace(reqPath))
	safeName := sanitizeTransferFilename(newName)
	if isRootPath(clean) || safeName == "" || safeName == "." || safeName == ".." {
		ps.auditFileResult("rename", false)
		payload, _ := messages.Marshal(map[string]any{
			"type":  "fs.op.res",
			"ok":    false,
			"error": "rename_invalid",
		})
		ps.channel.Reply(payload)
		return
	}
	dst := filepath.Join(filepath.Dir(clean), safeName)
	err := renameNoReplace(clean, dst)
	ps.auditFileResult("rename", err == nil)
	res := map[string]any{"type": "fs.op.res", "ok": err == nil, "path": dst}
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			res["error"] = "file_name_exists"
		} else {
			res["error"] = err.Error()
		}
	}
	payload, _ := messages.Marshal(res)
	ps.channel.Reply(payload)
}
