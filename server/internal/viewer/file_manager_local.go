package viewer

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

func localShortcuts() []fmShortcut {
	var out []fmShortcut
	home, _ := os.UserHomeDir()
	if home != "" {
		out = append(out, fmShortcut{Label: Localized("主目录", "Home"), Path: home})
		for _, pair := range [][2]string{{Localized("桌面", "Desktop"), "Desktop"}, {Localized("下载", "Download"), "Downloads"}, {Localized("文档", "Documents"), "Documents"}} {
			p := filepath.Join(home, pair[1])
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				out = append(out, fmShortcut{Label: pair[0], Path: p})
			}
		}
	}
	if runtime.GOOS == "windows" {
		out = append(out, fmShortcut{Label: Localized("此电脑", "This PC"), Path: "/"})
	} else {
		out = append(out, fmShortcut{Label: Localized("根目录", "Root"), Path: "/"})
	}
	return out
}

func listLocalWindowsDrives() []fmEntry {
	var out []fmEntry
	for c := 'A'; c <= 'Z'; c++ {
		root := fmt.Sprintf("%c:\\", c)
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			out = append(out, fmEntry{Name: root, Path: root, IsDir: true})
		}
	}
	return out
}

func (fm *FileManager) handleLocalList(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	shortcuts := localShortcuts()
	if reqPath == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			reqPath = home
		} else {
			reqPath = "."
		}
	}

	if runtime.GOOS == "windows" && (reqPath == "/" || reqPath == "\\") {
		writeJSON(w, http.StatusOK, fmListResp{
			Path:      "/",
			Parent:    "",
			Entries:   listLocalWindowsDrives(),
			Shortcuts: shortcuts,
		})
		return
	}

	cleanPath := filepath.Clean(reqPath)
	entries, err := os.ReadDir(cleanPath)
	if err != nil {
		writeJSON(w, http.StatusOK, fmListResp{
			Path:      cleanPath,
			Shortcuts: shortcuts,
			Error:     err.Error(),
		})
		return
	}

	items := make([]fmEntry, 0, len(entries))
	for _, de := range entries {
		name := de.Name()
		if strings.HasPrefix(name, ".") && runtime.GOOS != "windows" {
			continue
		}
		info, ierr := de.Info()
		if ierr != nil {
			continue
		}
		items = append(items, fmEntry{
			Name:    name,
			Path:    filepath.Join(cleanPath, name),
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

	writeJSON(w, http.StatusOK, fmListResp{
		Path:      cleanPath,
		Parent:    parent,
		Entries:   items,
		Shortcuts: shortcuts,
	})
}

func (fm *FileManager) handleLocalMkdir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Dir  string `json:"dir"`
		Name string `json:"name"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: Localized("参数错误", "Invalid arguments")})
		return
	}
	name := sanitizeFMFilename(req.Name)
	dir := strings.TrimSpace(req.Dir)
	if dir == "" || name == "" {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: Localized("文件夹名称或路径无效", "Invalid folder name or path")})
		return
	}
	target := filepath.Join(filepath.Clean(dir), name)
	if err := os.MkdirAll(target, 0o755); err != nil {
		writeJSON(w, http.StatusOK, fmMkdirResp{OK: false, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, fmMkdirResp{OK: true, Path: target})
}

func (fm *FileManager) handleLocalDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: Localized("参数错误", "Invalid arguments")})
		return
	}
	clean := filepath.Clean(strings.TrimSpace(req.Path))
	if clean == "" || clean == "." || clean == "/" || clean == "\\" || (len(clean) <= 3 && strings.HasSuffix(clean, ":\\")) {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: Localized("不允许删除根目录", "Cannot delete the root directory")})
		return
	}
	if err := os.RemoveAll(clean); err != nil {
		writeJSON(w, http.StatusOK, fmMkdirResp{OK: false, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, fmMkdirResp{OK: true, Path: clean})
}

func (fm *FileManager) handleLocalRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path    string `json:"path"`
		NewName string `json:"new_name"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: Localized("参数错误", "Invalid arguments")})
		return
	}
	clean := filepath.Clean(strings.TrimSpace(req.Path))
	newName := sanitizeFMFilename(req.NewName)
	if clean == "" || newName == "" {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: Localized("名称或路径无效", "Invalid name or path")})
		return
	}
	dst := filepath.Join(filepath.Dir(clean), newName)
	if err := os.Rename(clean, dst); err != nil {
		writeJSON(w, http.StatusOK, fmMkdirResp{OK: false, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, fmMkdirResp{OK: true, Path: dst})
}

func (fm *FileManager) handleLocalReveal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || strings.TrimSpace(req.Path) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false})
		return
	}
	revealLocalPath(req.Path)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
