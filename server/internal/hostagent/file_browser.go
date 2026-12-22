package hostagent

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"xdesk/server/internal/messages"
)

type remoteFSEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
}

// Limit concurrent remote file/folder downloads so repeated large directory zips cannot exhaust /tmp.
var fsGetSem = make(chan struct{}, 2)

func init() {
	// Clean up any stale temporary zip archives left behind by an unclean host exit.
	if matches, err := filepath.Glob(filepath.Join(os.TempDir(), "xdesk-dir-*.zip")); err == nil {
		for _, p := range matches {
			_ = os.Remove(p)
		}
	}
}

func listWindowsDrives() []remoteFSEntry {
	var out []remoteFSEntry
	for c := 'A'; c <= 'Z'; c++ {
		root := fmt.Sprintf("%c:\\", c)
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			out = append(out, remoteFSEntry{
				Name:  root,
				Path:  root,
				IsDir: true,
			})
		}
	}
	return out
}

func (a *Agent) handleFSList(ps *peerSession, reqPath string) {
	reqPath = strings.TrimSpace(reqPath)
	if reqPath == "" {
		if home := activeUserHomeDir(); home != "" {
			reqPath = home
		} else if home, err := os.UserHomeDir(); err == nil && home != "" {
			reqPath = home
		} else {
			reqPath = "."
		}
	}

	if runtime.GOOS == "windows" && (reqPath == "/" || reqPath == "\\") {
		payload, _ := json.Marshal(map[string]any{
			"type":    "fs.list.res",
			"path":    "/",
			"parent":  "",
			"entries": listWindowsDrives(),
		})
		a.sendCtrlJSON(ps, payload)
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
		a.sendCtrlJSON(ps, payload)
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
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})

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
	a.sendCtrlJSON(ps, payload)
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

func zipDirToTempFile(ctx context.Context, srcDir string, maxBytes int64) (string, int64, error) {
	tmp, err := os.CreateTemp("", "xdesk-dir-*.zip")
	if err != nil {
		return "", 0, err
	}
	tmpPath := tmp.Name()
	zw := zip.NewWriter(tmp)
	baseName := filepath.Base(srcDir)
	var totalRaw int64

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
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		_, copyErr := io.Copy(w, transferReader{ctx, f})
		_ = f.Close()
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
		return "", 0, fmt.Errorf("zip_too_large")
	}
	return tmpPath, fi.Size(), nil
}

func (ps *peerSession) registerFSGet(id string, rate int) (context.Context, func()) {
	parent := ps.rootCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	ps.fsCancelMu.Lock()
	if ps.fsCancels == nil {
		ps.fsCancels = make(map[string]context.CancelFunc)
		ps.fsRates = make(map[string]int)
	}
	if old := ps.fsCancels[id]; old != nil {
		old()
	}
	ps.fsCancels[id] = cancel
	ps.fsRates[id] = rate
	ps.fsCancelMu.Unlock()
	return ctx, func() {
		ps.fsCancelMu.Lock()
		if ctx.Err() == nil {
			delete(ps.fsCancels, id)
			delete(ps.fsRates, id)
		}
		cancel()
		ps.fsCancelMu.Unlock()
	}
}

func (ps *peerSession) cancelFSGet(id string) {
	ps.fsCancelMu.Lock()
	if fn := ps.fsCancels[id]; fn != nil {
		fn()
		delete(ps.fsCancels, id)
		delete(ps.fsRates, id)
	}
	ps.fsCancelMu.Unlock()
}

func (a *Agent) handleFSGet(dlCtx context.Context, ps *peerSession, id, filePath string, useBinary bool, reqOffset int64) {
	select {
	case fsGetSem <- struct{}{}:
		defer func() { <-fsGetSem }()
	case <-dlCtx.Done():
		return
	}

	completed := false
	defer func() {
		if !completed && dlCtx.Err() != nil {
			a.auditTool(ps, "files.download.interrupted")
			return
		}
		a.auditFileResult(ps, "download", completed)
	}()
	filePath = filepath.Clean(strings.TrimSpace(filePath))
	sendErr := func(msg string, args ...string) {
		payload, _ := messages.Marshal(map[string]any{
			"type":  "fs.file.ack",
			"id":    id,
			"ok":    false,
			"error": msg, "error_args": args,
		})
		ps.sendControl(dlCtx, payload, false, true)
	}
	if filePath == "" {
		sendErr("path_missing")
		return
	}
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
		tmpZip, zipSize, zerr := zipDirToTempFile(dlCtx, filePath, maxTransferFileBytes)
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
	shaDigest, _ := transferSHA256(dlCtx, targetPath)
	if dlCtx.Err() != nil {
		return
	}

	offset := reqOffset
	if isDir || offset < 0 || offset >= size {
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
	if !ps.sendControl(dlCtx, startMsg, false, true) {
		return
	}

	buf := make([]byte, fsChunkBytes)
	canBin := useBinary && len(id) > 0 && len(id) < 255
	for idx := 0; idx < chunks; idx++ {
		// Reserve space on the reliable channel for interactive controls.
		for {
			ps.ctrlLock.Lock()
			ch := ps.ctrlCh
			ps.ctrlLock.Unlock()
			if len(ps.relayCtrlCh) < 8 && (ch == nil || ch.BufferedAmount() < 128*1024) {
				break
			}
			select {
			case <-dlCtx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
		if dlCtx.Err() != nil {
			return
		}
		n, readErr := io.ReadFull(f, buf[:min(int64(len(buf)), remaining)])
		if readErr != nil {
			sendErr("file_read_failed", readErr.Error())
			return
		}
		if canBin {
			frame := make([]byte, 6+len(id)+n)
			frame[0] = 0x02
			frame[1] = byte(len(id))
			copy(frame[2:2+len(id)], id)
			binary.BigEndian.PutUint32(frame[2+len(id):6+len(id)], uint32(idx))
			copy(frame[6+len(id):], buf[:n])
			if !ps.sendControl(dlCtx, frame, true, true) {
				return
			}
		} else {
			chunkMsg, _ := json.Marshal(map[string]any{
				"type":  "fs.file.chunk",
				"id":    id,
				"index": idx,
				"data":  base64.StdEncoding.EncodeToString(buf[:n]),
			})
			if !ps.sendControl(dlCtx, chunkMsg, false, true) {
				return
			}
		}
		remaining -= int64(n)
		ps.fsCancelMu.Lock()
		rate := ps.fsRates[id]
		ps.fsCancelMu.Unlock()
		if rate > 0 {
			rate = max(64*1024, rate)
			time.Sleep(time.Duration(n) * time.Second / time.Duration(rate))
		} else if idx%8 == 7 {
			time.Sleep(2 * time.Millisecond)
		}
	}
	completed = remaining == 0
}

func (a *Agent) auditFileResult(ps *peerSession, operation string, succeeded bool) {
	outcome := ".failed"
	if succeeded {
		outcome = ".ok"
	}
	a.auditTool(ps, "files."+operation+outcome)
}

func isRootPath(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." || clean == "/" || clean == "\\" {
		return true
	}
	return filepath.Dir(clean) == clean
}

func (a *Agent) handleFSMkdir(ps *peerSession, dir, name string) {
	dir = strings.TrimSpace(dir)
	cleanName := sanitizeTransferFilename(name)
	if dir == "" || cleanName == "" || cleanName == "." || cleanName == ".." {
		payload, _ := messages.Marshal(map[string]any{
			"type":  "fs.mkdir.res",
			"ok":    false,
			"error": "folder_invalid",
		})
		a.sendCtrlJSON(ps, payload)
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
	a.sendCtrlJSON(ps, payload)
}

func (a *Agent) handleFSDelete(ps *peerSession, reqPath string) {
	clean := filepath.Clean(strings.TrimSpace(reqPath))
	if isRootPath(clean) {
		a.auditFileResult(ps, "delete", false)
		payload, _ := messages.Marshal(map[string]any{
			"type":  "fs.op.res",
			"ok":    false,
			"error": "delete_root",
		})
		a.sendCtrlJSON(ps, payload)
		return
	}
	err := os.RemoveAll(clean)
	a.auditFileResult(ps, "delete", err == nil)
	res := map[string]any{"type": "fs.op.res", "ok": err == nil}
	if err != nil {
		res["error"] = err.Error()
	}
	payload, _ := json.Marshal(res)
	a.sendCtrlJSON(ps, payload)
}

func (a *Agent) handleFSRename(ps *peerSession, reqPath, newName string) {
	clean := filepath.Clean(strings.TrimSpace(reqPath))
	safeName := sanitizeTransferFilename(newName)
	if isRootPath(clean) || safeName == "" || safeName == "." || safeName == ".." {
		a.auditFileResult(ps, "rename", false)
		payload, _ := messages.Marshal(map[string]any{
			"type":  "fs.op.res",
			"ok":    false,
			"error": "rename_invalid",
		})
		a.sendCtrlJSON(ps, payload)
		return
	}
	dst := filepath.Join(filepath.Dir(clean), safeName)
	err := os.Rename(clean, dst)
	a.auditFileResult(ps, "rename", err == nil)
	res := map[string]any{"type": "fs.op.res", "ok": err == nil, "path": dst}
	if err != nil {
		res["error"] = err.Error()
	}
	payload, _ := json.Marshal(res)
	a.sendCtrlJSON(ps, payload)
}
