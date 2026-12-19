package viewer

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed filemanager.html
var fileManagerHTML string

type fmEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
}

type fmShortcut struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

type fmListResp struct {
	Path      string       `json:"path"`
	Parent    string       `json:"parent"`
	Entries   []fmEntry    `json:"entries"`
	Shortcuts []fmShortcut `json:"shortcuts,omitempty"`
	Error     string       `json:"error,omitempty"`
}

type fmMkdirResp struct {
	OK    bool   `json:"ok"`
	Path  string `json:"path,omitempty"`
	Error string `json:"error,omitempty"`
}

type fmTransferTask struct {
	ID          string `json:"id"`
	Direction   string `json:"direction"` // "upload" | "download"
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Transferred int64  `json:"transferred"`
	Pct         int    `json:"pct"`
	SpeedBPS    int64  `json:"speed_bps"`
	Status      string `json:"status"` // "queued" | "running" | "done" | "error"
	Error       string `json:"error,omitempty"`
	DestPath    string `json:"dest_path,omitempty"`
	StartedAt   int64  `json:"started_at"`
}

type fmJob struct {
	taskID        string
	direction     string
	localPath     string
	remotePath    string
	remoteSize    int64
	localDir      string
	remoteDir     string
	isDir         bool
	cleanupTmpDir string
}

type activeDownload struct {
	taskID      string
	localDir    string
	partPath    string
	destPath    string
	tmpPath     string
	expectedSHA string
	file        *os.File
	size        int64
	expected    int
	received    int
	written     int64
	startedAt   time.Time
	doneCh      chan error
}

// FileManager hosts a loopback-only HTTP API + embedded dual-pane UI so native
// viewers on macOS and Windows get a standalone UU-Remote-style file transfer window.
type FileManager struct {
	sess   *Session
	token  string
	srv    *http.Server
	addr   string
	ctx    context.Context
	cancel context.CancelFunc

	remoteListMu sync.Mutex
	listWaitMu   sync.Mutex
	listWaitCh   chan fmListResp

	mkdirWaitMu sync.Mutex
	mkdirWaitCh chan fmMkdirResp

	opWaitMu    sync.Mutex
	opWaitCh    chan fmMkdirResp

	ackMu       sync.Mutex
	uploadAcks  map[string]chan fileAckMsg

	dlMu     sync.Mutex
	activeDL map[string]*activeDownload

	tasksMu       sync.Mutex
	tasks         []*fmTransferTask
	jobCh         chan fmJob
	cancelMu      sync.Mutex
	canceled      map[string]bool
	runningCancel map[string]context.CancelFunc
}

type fileAckMsg struct {
	OK    bool
	Path  string
	Error string
}

func newFileManager(s *Session) (*FileManager, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var tokBytes [24]byte
	_, _ = rand.Read(tokBytes[:])
	token := hex.EncodeToString(tokBytes[:])

	ctx, cancel := context.WithCancel(context.Background())
	fm := &FileManager{
		sess:       s,
		token:      token,
		addr:       ln.Addr().String(),
		ctx:        ctx,
		cancel:     cancel,
		uploadAcks:    make(map[string]chan fileAckMsg),
		activeDL:      make(map[string]*activeDownload),
		jobCh:         make(chan fmJob, 128),
		canceled:      make(map[string]bool),
		runningCancel: make(map[string]context.CancelFunc),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", fm.handleIndex)
	mux.HandleFunc("/api/local/list", fm.withAuth(fm.handleLocalList))
	mux.HandleFunc("/api/local/mkdir", fm.withAuth(fm.handleLocalMkdir))
	mux.HandleFunc("/api/local/delete", fm.withAuth(fm.handleLocalDelete))
	mux.HandleFunc("/api/local/rename", fm.withAuth(fm.handleLocalRename))
	mux.HandleFunc("/api/local/reveal", fm.withAuth(fm.handleLocalReveal))
	mux.HandleFunc("/api/remote/list", fm.withAuth(fm.handleRemoteList))
	mux.HandleFunc("/api/remote/mkdir", fm.withAuth(fm.handleRemoteMkdir))
	mux.HandleFunc("/api/remote/delete", fm.withAuth(fm.handleRemoteDelete))
	mux.HandleFunc("/api/remote/rename", fm.withAuth(fm.handleRemoteRename))
	mux.HandleFunc("/api/transfer/upload", fm.withAuth(fm.handleTransferUpload))
	mux.HandleFunc("/api/transfer/upload-stream", fm.withAuth(fm.handleTransferUploadStream))
	mux.HandleFunc("/api/transfer/download", fm.withAuth(fm.handleTransferDownload))
	mux.HandleFunc("/api/transfers", fm.withAuth(fm.handleTransfers))
	mux.HandleFunc("/api/transfers/cancel", fm.withAuth(fm.handleTransfersCancel))
	mux.HandleFunc("/api/transfers/clear", fm.withAuth(fm.handleTransfersClear))
	mux.HandleFunc("/api/window/drag", fm.withAuth(fm.handleWindowAction("drag")))
	mux.HandleFunc("/api/window/minimize", fm.withAuth(fm.handleWindowAction("minimize")))
	mux.HandleFunc("/api/window/maximize", fm.withAuth(fm.handleWindowAction("maximize")))
	mux.HandleFunc("/api/window/close", fm.withAuth(fm.handleWindowAction("close")))

	fm.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = fm.srv.Serve(ln)
	}()
	go fm.workerLoop()
	return fm, nil
}

func (fm *FileManager) handleWindowAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ipcBase := strings.TrimRight(strings.TrimSpace(os.Getenv("XDESK_TAURI_IPC")), "/")
		ipcTok := strings.TrimSpace(os.Getenv("XDESK_TAURI_IPC_TOKEN"))
		if ipcBase == "" || ipcTok == "" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false})
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, ipcBase+"/window/"+action, strings.NewReader("{}"))
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false})
			return
		}
		req.Header.Set("X-XDesk-IPC-Token", ipcTok)
		req.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err := client.Do(req)
		if err == nil && resp != nil {
			_ = resp.Body.Close()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": err == nil})
	}
}

func (fm *FileManager) URL() string {
	dev := fm.sess.cfg.DeviceName
	if dev == "" {
		dev = "远端设备"
	}
	theme := strings.ToLower(strings.TrimSpace(fm.sess.cfg.Theme))
	if theme == "" {
		theme = strings.ToLower(strings.TrimSpace(os.Getenv("XDESK_THEME")))
	}
	if theme != "light" && theme != "dark" {
		theme = "system"
	}
	return fmt.Sprintf("http://%s/?token=%s&device=%s&theme=%s", fm.addr, url.QueryEscape(fm.token), url.QueryEscape(dev), url.QueryEscape(theme))
}

func (fm *FileManager) Close() {
	if fm == nil {
		return
	}
	fm.cancel()
	fm.dlMu.Lock()
	for id, dl := range fm.activeDL {
		if dl.file != nil {
			_ = dl.file.Close()
		}
		// Keep resumable .xdesk.part on unexpected session close when SHA-256 is known.
		if dl.tmpPath != "" && dl.expectedSHA == "" {
			_ = os.Remove(dl.tmpPath)
		}
		select {
		case dl.doneCh <- fmt.Errorf("会话已关闭"):
		default:
		}
		delete(fm.activeDL, id)
	}
	fm.dlMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = fm.srv.Shutdown(ctx)
	if ipcBase := strings.TrimRight(strings.TrimSpace(os.Getenv("XDESK_TAURI_IPC")), "/"); ipcBase != "" {
		if ipcTok := strings.TrimSpace(os.Getenv("XDESK_TAURI_IPC_TOKEN")); ipcTok != "" {
			if req, err := http.NewRequest(http.MethodPost, ipcBase+"/window/close", strings.NewReader("{}")); err == nil {
				req.Header.Set("X-XDesk-IPC-Token", ipcTok)
				req.Header.Set("Content-Type", "application/json")
				client := &http.Client{Timeout: 800 * time.Millisecond}
				if resp, err := client.Do(req); err == nil && resp != nil {
					_ = resp.Body.Close()
				}
			}
		}
	}
}

func (fm *FileManager) checkToken(r *http.Request) bool {
	got := r.Header.Get("X-XDesk-Token")
	if got == "" {
		got = r.URL.Query().Get("token")
	}
	return len(got) == len(fm.token) && subtle.ConstantTimeCompare([]byte(got), []byte(fm.token)) == 1
}

func (fm *FileManager) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !fm.checkToken(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (fm *FileManager) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if !fm.checkToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(fileManagerHTML))
}

func localShortcuts() []fmShortcut {
	var out []fmShortcut
	home, _ := os.UserHomeDir()
	if home != "" {
		out = append(out, fmShortcut{Label: "主目录", Path: home})
		for _, pair := range [][2]string{{"桌面", "Desktop"}, {"下载", "Downloads"}, {"文档", "Documents"}} {
			p := filepath.Join(home, pair[1])
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				out = append(out, fmShortcut{Label: pair[0], Path: p})
			}
		}
	}
	if runtime.GOOS == "windows" {
		out = append(out, fmShortcut{Label: "此电脑", Path: "/"})
	} else {
		out = append(out, fmShortcut{Label: "根目录", Path: "/"})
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
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: "参数错误"})
		return
	}
	name := sanitizeFMFilename(req.Name)
	dir := strings.TrimSpace(req.Dir)
	if dir == "" || name == "" {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: "文件夹名称或路径无效"})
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
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: "参数错误"})
		return
	}
	clean := filepath.Clean(strings.TrimSpace(req.Path))
	if clean == "" || clean == "." || clean == "/" || clean == "\\" || (len(clean) <= 3 && strings.HasSuffix(clean, ":\\")) {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: "不允许删除根目录"})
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
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: "参数错误"})
		return
	}
	clean := filepath.Clean(strings.TrimSpace(req.Path))
	newName := sanitizeFMFilename(req.NewName)
	if clean == "" || newName == "" {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: "名称或路径无效"})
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

func (fm *FileManager) handleRemoteList(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))

	fm.remoteListMu.Lock()
	defer fm.remoteListMu.Unlock()

	ch := make(chan fmListResp, 1)
	fm.listWaitMu.Lock()
	fm.listWaitCh = ch
	fm.listWaitMu.Unlock()
	defer func() {
		fm.listWaitMu.Lock()
		if fm.listWaitCh == ch {
			fm.listWaitCh = nil
		}
		fm.listWaitMu.Unlock()
	}()

	if !fm.sess.sendControlPacket(map[string]any{
		"type": "fs.list",
		"path": reqPath,
	}) {
		writeJSON(w, http.StatusOK, fmListResp{Path: reqPath, Error: "控制通道未就绪，请等待连接恢复"})
		return
	}

	select {
	case resp := <-ch:
		writeJSON(w, http.StatusOK, resp)
	case <-time.After(10 * time.Second):
		writeJSON(w, http.StatusOK, fmListResp{Path: reqPath, Error: "读取远端目录超时"})
	case <-r.Context().Done():
		return
	}
}

func (fm *FileManager) handleRemoteMkdir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Dir  string `json:"dir"`
		Name string `json:"name"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: "参数错误"})
		return
	}

	ch := make(chan fmMkdirResp, 1)
	fm.mkdirWaitMu.Lock()
	fm.mkdirWaitCh = ch
	fm.mkdirWaitMu.Unlock()
	defer func() {
		fm.mkdirWaitMu.Lock()
		if fm.mkdirWaitCh == ch {
			fm.mkdirWaitCh = nil
		}
		fm.mkdirWaitMu.Unlock()
	}()

	if !fm.sess.sendControlPacket(map[string]any{
		"type": "fs.mkdir",
		"dir":  strings.TrimSpace(req.Dir),
		"name": strings.TrimSpace(req.Name),
	}) {
		writeJSON(w, http.StatusOK, fmMkdirResp{OK: false, Error: "控制通道未就绪"})
		return
	}

	select {
	case resp := <-ch:
		writeJSON(w, http.StatusOK, resp)
	case <-time.After(5 * time.Second):
		writeJSON(w, http.StatusOK, fmMkdirResp{OK: false, Error: "远端创建文件夹超时（被控端可能需升级到最新版本）"})
	case <-r.Context().Done():
		return
	}
}

func (fm *FileManager) sendRemoteOp(r *http.Request, pkt map[string]any, timeoutMsg string) fmMkdirResp {
	ch := make(chan fmMkdirResp, 1)
	fm.opWaitMu.Lock()
	fm.opWaitCh = ch
	fm.opWaitMu.Unlock()
	defer func() {
		fm.opWaitMu.Lock()
		if fm.opWaitCh == ch {
			fm.opWaitCh = nil
		}
		fm.opWaitMu.Unlock()
	}()
	if !fm.sess.sendControlPacket(pkt) {
		return fmMkdirResp{OK: false, Error: "控制通道未就绪"}
	}
	select {
	case resp := <-ch:
		return resp
	case <-time.After(8 * time.Second):
		return fmMkdirResp{OK: false, Error: timeoutMsg}
	case <-r.Context().Done():
		return fmMkdirResp{OK: false, Error: "请求已取消"}
	}
}

func (fm *FileManager) handleRemoteDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || strings.TrimSpace(req.Path) == "" {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: "参数错误"})
		return
	}
	resp := fm.sendRemoteOp(r, map[string]any{
		"type": "fs.delete",
		"path": strings.TrimSpace(req.Path),
	}, "远端删除超时（被控端可能需升级到最新版本）")
	writeJSON(w, http.StatusOK, resp)
}

func (fm *FileManager) handleRemoteRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path    string `json:"path"`
		NewName string `json:"new_name"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || strings.TrimSpace(req.Path) == "" || strings.TrimSpace(req.NewName) == "" {
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: "参数错误"})
		return
	}
	resp := fm.sendRemoteOp(r, map[string]any{
		"type":     "fs.rename",
		"path":     strings.TrimSpace(req.Path),
		"new_name": strings.TrimSpace(req.NewName),
	}, "远端重命名超时（被控端可能需升级到最新版本）")
	writeJSON(w, http.StatusOK, resp)
}

func (fm *FileManager) handleTransferUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		LocalPaths []string `json:"local_paths"`
		RemoteDir  string   `json:"remote_dir"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.LocalPaths) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "未选择文件"})
		return
	}
	queued := 0
	for _, lp := range req.LocalPaths {
		lp = strings.TrimSpace(lp)
		if lp == "" {
			continue
		}
		info, err := os.Stat(lp)
		if err != nil {
			continue
		}
		dispName := info.Name()
		dispSize := info.Size()
		if info.IsDir() {
			dispName += ".zip"
			dispSize = 0
		}
		tid := randomTransferID()
		task := &fmTransferTask{
			ID:        tid,
			Direction: "upload",
			Name:      dispName,
			Size:      dispSize,
			Status:    "queued",
			StartedAt: time.Now().UnixMilli(),
		}
		fm.addTask(task)
		fm.jobCh <- fmJob{
			taskID:    tid,
			direction: "upload",
			localPath: lp,
			remoteDir: strings.TrimSpace(req.RemoteDir),
			isDir:     info.IsDir(),
		}
		queued++
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queued": queued})
}

func (fm *FileManager) handleTransferDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		RemoteItems []struct {
			Path string `json:"path"`
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"remote_items"`
		LocalDir string `json:"local_dir"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.RemoteItems) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "未选择远端文件"})
		return
	}
	localDir := strings.TrimSpace(req.LocalDir)
	if localDir == "" || localDir == "/" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			localDir = filepath.Join(home, "Downloads")
		} else {
			localDir = os.TempDir()
		}
	}
	queued := 0
	for _, item := range req.RemoteItems {
		rp := strings.TrimSpace(item.Path)
		if rp == "" {
			continue
		}
		name := item.Name
		if name == "" {
			name = filepath.Base(rp)
		}
		tid := randomTransferID()
		task := &fmTransferTask{
			ID:        tid,
			Direction: "download",
			Name:      name,
			Size:      item.Size,
			Status:    "queued",
			StartedAt: time.Now().UnixMilli(),
		}
		fm.addTask(task)
		fm.jobCh <- fmJob{
			taskID:     tid,
			direction:  "download",
			remotePath: rp,
			remoteSize: item.Size,
			localDir:   localDir,
		}
		queued++
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queued": queued})
}

func (fm *FileManager) handleTransfers(w http.ResponseWriter, _ *http.Request) {
	fm.tasksMu.Lock()
	out := make([]fmTransferTask, 0, len(fm.tasks))
	for _, t := range fm.tasks {
		out = append(out, *t)
	}
	fm.tasksMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"tasks": out})
}

func (fm *FileManager) handleTransferUploadStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rawName, _ := url.QueryUnescape(r.Header.Get("X-Filename"))
	rawDir, _ := url.QueryUnescape(r.Header.Get("X-Remote-Dir"))
	name := sanitizeFMFilename(rawName)
	remoteDir := strings.TrimSpace(rawDir)
	if name == "" || remoteDir == "" || remoteDir == "/" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "文件名或远端目录无效"})
		return
	}
	tmpDir, err := os.MkdirTemp("", "xdesk-drop-")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	dst := filepath.Join(tmpDir, name)
	f, err := os.Create(dst)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	n, copyErr := io.Copy(f, io.LimitReader(r.Body, maxViewerFileBytes+1))
	_ = f.Close()
	if copyErr != nil || n <= 0 || n > maxViewerFileBytes {
		_ = os.RemoveAll(tmpDir)
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "文件无效或超过 512 MB 上限"})
		return
	}
	tid := randomTransferID()
	fm.addTask(&fmTransferTask{
		ID:        tid,
		Direction: "upload",
		Name:      name,
		Size:      n,
		Status:    "queued",
		StartedAt: time.Now().UnixMilli(),
	})
	fm.jobCh <- fmJob{
		taskID:        tid,
		direction:     "upload",
		localPath:     dst,
		remoteDir:     remoteDir,
		cleanupTmpDir: tmpDir,
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": tid})
}

func (fm *FileManager) handleTransfersCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false})
		return
	}
	id := strings.TrimSpace(req.ID)
	fm.cancelMu.Lock()
	fm.canceled[id] = true
	fn := fm.runningCancel[id]
	fm.cancelMu.Unlock()
	if fn != nil {
		fn()
	}
	fm.updateTask(id, func(t *fmTransferTask) {
		if t.Status == "queued" || t.Status == "running" {
			t.Status = "canceled"
			t.Error = "已取消"
		}
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (fm *FileManager) isTaskCanceled(id string) bool {
	fm.cancelMu.Lock()
	c := fm.canceled[id]
	fm.cancelMu.Unlock()
	return c
}

func (fm *FileManager) handleTransfersClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	fm.tasksMu.Lock()
	kept := fm.tasks[:0]
	for _, t := range fm.tasks {
		if t.Status == "queued" || t.Status == "running" {
			kept = append(kept, t)
		}
	}
	fm.tasks = kept
	fm.tasksMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (fm *FileManager) addTask(t *fmTransferTask) {
	fm.tasksMu.Lock()
	fm.tasks = append([]*fmTransferTask{t}, fm.tasks...)
	if len(fm.tasks) > 100 {
		fm.tasks = fm.tasks[:100]
	}
	fm.tasksMu.Unlock()
}

func (fm *FileManager) updateTask(id string, fn func(t *fmTransferTask)) {
	fm.tasksMu.Lock()
	for _, t := range fm.tasks {
		if t.ID == id {
			fn(t)
			break
		}
	}
	fm.tasksMu.Unlock()
}

