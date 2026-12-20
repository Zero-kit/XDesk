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
)

type remoteFSEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
}

const fsChunkBytes = 32 * 1024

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
		payload, _ := json.Marshal(map[string]any{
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

func zipDirToTempFile(srcDir string, maxBytes int64) (string, int64, error) {
	tmp, err := os.CreateTemp("", "xdesk-dir-*.zip")
	if err != nil {
		return "", 0, err
	}
	tmpPath := tmp.Name()
	zw := zip.NewWriter(tmp)
	baseName := filepath.Base(srcDir)
	var totalRaw int64

	walkErr := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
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
			return fmt.Errorf("文件夹体积过大（超过上限）")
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
		_, copyErr := io.Copy(w, f)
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
		return "", 0, fmt.Errorf("压缩后超过 512 MB 上限")
	}
	return tmpPath, fi.Size(), nil
}

func (ps *peerSession) registerFSGet(id string) (context.Context, func()) {
	parent := ps.rootCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	ps.fsCancelMu.Lock()
	if ps.fsCancels == nil {
		ps.fsCancels = make(map[string]context.CancelFunc)
	}
	if old := ps.fsCancels[id]; old != nil {
		old()
	}
	ps.fsCancels[id] = cancel
	ps.fsCancelMu.Unlock()
	return ctx, func() {
		cancel()
		ps.fsCancelMu.Lock()
		delete(ps.fsCancels, id)
		ps.fsCancelMu.Unlock()
	}
}

func (ps *peerSession) cancelFSGet(id string) {
	ps.fsCancelMu.Lock()
	if fn := ps.fsCancels[id]; fn != nil {
		fn()
		delete(ps.fsCancels, id)
	}
	ps.fsCancelMu.Unlock()
}

func (a *Agent) handleFSGet(ps *peerSession, id, filePath string, useBinary bool, reqOffset int64) {
	dlCtx, cleanup := ps.registerFSGet(id)
	defer cleanup()
	select {
	case fsGetSem <- struct{}{}:
		defer func() { <-fsGetSem }()
	case <-dlCtx.Done():
		return
	}

	filePath = filepath.Clean(strings.TrimSpace(filePath))
	sendErr := func(msg string) {
		payload, _ := json.Marshal(map[string]any{
			"type":  "fs.file.ack",
			"id":    id,
			"ok":    false,
			"error": msg,
		})
		a.sendCtrlJSON(ps, payload)
	}
	if filePath == "" {
		sendErr("文件路径为空")
		return
	}
	info, err := os.Stat(filePath)
	if err != nil {
		sendErr("无法读取文件: " + err.Error())
		return
	}
	targetPath := filePath
	sendName := info.Name()
	size := info.Size()
	isDir := info.IsDir()
	if isDir {
		tmpZip, zipSize, zerr := zipDirToTempFile(filePath, maxTransferFileBytes)
		if zerr != nil {
			sendErr("打包文件夹失败: " + zerr.Error())
			return
		}
		defer os.Remove(tmpZip)
		targetPath = tmpZip
		sendName = info.Name() + ".zip"
		size = zipSize
	}
	if size <= 0 {
		sendErr("空文件无法下载")
		return
	}
	if size > maxTransferFileBytes {
		sendErr("文件超过 512 MB 上限")
		return
	}
	shaDigest, _ := computeFileSHA256(targetPath)

	offset := reqOffset
	if isDir || offset < 0 || offset >= size {
		offset = 0
	}

	f, err := os.Open(targetPath)
	if err != nil {
		sendErr("打开文件失败: " + err.Error())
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
	a.sendCtrlJSON(ps, startMsg)

	buf := make([]byte, fsChunkBytes)
	canBin := useBinary && len(id) > 0 && len(id) < 255
	for idx := 0; idx < chunks; idx++ {
		if dlCtx.Err() != nil {
			return
		}
		n, readErr := io.ReadFull(f, buf)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			sendErr("读取文件失败: " + readErr.Error())
			return
		}
		if n == 0 {
			break
		}
		if canBin {
			frame := make([]byte, 6+len(id)+n)
			frame[0] = 0x02
			frame[1] = byte(len(id))
			copy(frame[2:2+len(id)], id)
			binary.BigEndian.PutUint32(frame[2+len(id):6+len(id)], uint32(idx))
			copy(frame[6+len(id):], buf[:n])
			a.sendCtrlBinary(ps, frame)
		} else {
			chunkMsg, _ := json.Marshal(map[string]any{
				"type":  "fs.file.chunk",
				"id":    id,
				"index": idx,
				"data":  base64.StdEncoding.EncodeToString(buf[:n]),
			})
			a.sendCtrlJSON(ps, chunkMsg)
		}
		if idx%8 == 7 {
			time.Sleep(2 * time.Millisecond)
		}
	}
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
		payload, _ := json.Marshal(map[string]any{
			"type":  "fs.mkdir.res",
			"ok":    false,
			"error": "无效的文件夹名称或路径",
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
		payload, _ := json.Marshal(map[string]any{
			"type":  "fs.op.res",
			"ok":    false,
			"error": "禁止删除根目录或磁盘根路径",
		})
		a.sendCtrlJSON(ps, payload)
		return
	}
	err := os.RemoveAll(clean)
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
		payload, _ := json.Marshal(map[string]any{
			"type":  "fs.op.res",
			"ok":    false,
			"error": "无效的路径或新名称",
		})
		a.sendCtrlJSON(ps, payload)
		return
	}
	dst := filepath.Join(filepath.Dir(clean), safeName)
	err := os.Rename(clean, dst)
	res := map[string]any{"type": "fs.op.res", "ok": err == nil, "path": dst}
	if err != nil {
		res["error"] = err.Error()
	}
	payload, _ := json.Marshal(res)
	a.sendCtrlJSON(ps, payload)
}
