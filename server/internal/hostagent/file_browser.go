package hostagent

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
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

func (a *Agent) handleFSGet(ps *peerSession, id, filePath string) {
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
	if info.IsDir() {
		sendErr("暂不支持直接下载文件夹")
		return
	}
	size := info.Size()
	if size <= 0 {
		sendErr("空文件无法下载")
		return
	}
	if size > maxTransferFileBytes {
		sendErr("文件超过 512 MB 上限")
		return
	}
	f, err := os.Open(filePath)
	if err != nil {
		sendErr("打开文件失败: " + err.Error())
		return
	}
	defer f.Close()

	chunks := int((size + fsChunkBytes - 1) / fsChunkBytes)
	startMsg, _ := json.Marshal(map[string]any{
		"type":   "fs.file.start",
		"id":     id,
		"name":   info.Name(),
		"size":   size,
		"chunks": chunks,
	})
	a.sendCtrlJSON(ps, startMsg)

	buf := make([]byte, fsChunkBytes)
	for idx := 0; idx < chunks; idx++ {
		if ps.rootCtx != nil && ps.rootCtx.Err() != nil {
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
		chunkMsg, _ := json.Marshal(map[string]any{
			"type":  "fs.file.chunk",
			"id":    id,
			"index": idx,
			"data":  base64.StdEncoding.EncodeToString(buf[:n]),
		})
		a.sendCtrlJSON(ps, chunkMsg)
		if idx%8 == 7 {
			time.Sleep(2 * time.Millisecond)
		}
	}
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

