package viewer

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	taskID     string
	direction  string
	localPath  string
	remotePath string
	localDir   string
	remoteDir  string
}

type activeDownload struct {
	taskID    string
	localDir  string
	destPath  string
	tmpPath   string
	file      *os.File
	size      int64
	expected  int
	received  int
	written   int64
	startedAt time.Time
	doneCh    chan error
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

	ackMu       sync.Mutex
	uploadAcks  map[string]chan fileAckMsg

	dlMu     sync.Mutex
	activeDL map[string]*activeDownload

	tasksMu sync.Mutex
	tasks   []*fmTransferTask
	jobCh   chan fmJob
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
		uploadAcks: make(map[string]chan fileAckMsg),
		activeDL:   make(map[string]*activeDownload),
		jobCh:      make(chan fmJob, 128),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", fm.handleIndex)
	mux.HandleFunc("/api/local/list", fm.withAuth(fm.handleLocalList))
	mux.HandleFunc("/api/local/mkdir", fm.withAuth(fm.handleLocalMkdir))
	mux.HandleFunc("/api/local/reveal", fm.withAuth(fm.handleLocalReveal))
	mux.HandleFunc("/api/remote/list", fm.withAuth(fm.handleRemoteList))
	mux.HandleFunc("/api/remote/mkdir", fm.withAuth(fm.handleRemoteMkdir))
	mux.HandleFunc("/api/transfer/upload", fm.withAuth(fm.handleTransferUpload))
	mux.HandleFunc("/api/transfer/download", fm.withAuth(fm.handleTransferDownload))
	mux.HandleFunc("/api/transfers", fm.withAuth(fm.handleTransfers))
	mux.HandleFunc("/api/transfers/clear", fm.withAuth(fm.handleTransfersClear))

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

func (fm *FileManager) URL() string {
	dev := fm.sess.cfg.DeviceName
	if dev == "" {
		dev = "远端设备"
	}
	return fmt.Sprintf("http://%s/?token=%s&device=%s", fm.addr, url.QueryEscape(fm.token), url.QueryEscape(dev))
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
		if dl.tmpPath != "" {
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
		if err != nil || info.IsDir() {
			continue
		}
		tid := randomTransferID()
		task := &fmTransferTask{
			ID:        tid,
			Direction: "upload",
			Name:      info.Name(),
			Size:      info.Size(),
			Status:    "queued",
			StartedAt: time.Now().UnixMilli(),
		}
		fm.addTask(task)
		fm.jobCh <- fmJob{
			taskID:    tid,
			direction: "upload",
			localPath: lp,
			remoteDir: strings.TrimSpace(req.RemoteDir),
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

func (fm *FileManager) workerLoop() {
	for {
		select {
		case <-fm.ctx.Done():
			return
		case job := <-fm.jobCh:
			if job.direction == "upload" {
				fm.runUploadJob(job)
			} else {
				fm.runDownloadJob(job)
			}
		}
	}
}

func (fm *FileManager) runUploadJob(job fmJob) {
	started := time.Now()
	fm.updateTask(job.taskID, func(t *fmTransferTask) {
		t.Status = "running"
		t.StartedAt = started.UnixMilli()
	})

	wireID := randomTransferID()
	ackCh := make(chan fileAckMsg, 1)
	fm.ackMu.Lock()
	fm.uploadAcks[wireID] = ackCh
	fm.ackMu.Unlock()
	defer func() {
		fm.ackMu.Lock()
		delete(fm.uploadAcks, wireID)
		fm.ackMu.Unlock()
	}()

	_, err := fm.sess.SendFileToDir(wireID, job.localPath, job.remoteDir, func(sent, total int64) {
		elapsed := time.Since(started).Seconds()
		var speed int64
		if elapsed > 0.05 {
			speed = int64(float64(sent) / elapsed)
		}
		pct := 0
		if total > 0 {
			pct = int((sent * 100) / total)
		}
		fm.updateTask(job.taskID, func(t *fmTransferTask) {
			t.Transferred = sent
			t.Size = total
			t.Pct = pct
			t.SpeedBPS = speed
		})
	})
	if err != nil {
		fm.updateTask(job.taskID, func(t *fmTransferTask) {
			t.Status = "error"
			t.Error = err.Error()
		})
		return
	}

	select {
	case ack := <-ackCh:
		if ack.OK {
			fm.updateTask(job.taskID, func(t *fmTransferTask) {
				t.Status = "done"
				t.Pct = 100
				t.DestPath = ack.Path
			})
		} else {
			fm.updateTask(job.taskID, func(t *fmTransferTask) {
				t.Status = "error"
				t.Error = ack.Error
			})
		}
	case <-time.After(4 * time.Second):
		// All chunks were already transmitted over reliable QUIC/DataChannel.
		fm.updateTask(job.taskID, func(t *fmTransferTask) {
			t.Status = "done"
			t.Pct = 100
		})
	case <-fm.ctx.Done():
		return
	}
}

func (fm *FileManager) runDownloadJob(job fmJob) {
	started := time.Now()
	fm.updateTask(job.taskID, func(t *fmTransferTask) {
		t.Status = "running"
		t.StartedAt = started.UnixMilli()
	})

	dlID := randomTransferID()
	dl := &activeDownload{
		taskID:    job.taskID,
		localDir:  job.localDir,
		startedAt: started,
		doneCh:    make(chan error, 1),
	}
	fm.dlMu.Lock()
	fm.activeDL[dlID] = dl
	fm.dlMu.Unlock()
	defer func() {
		fm.dlMu.Lock()
		delete(fm.activeDL, dlID)
		fm.dlMu.Unlock()
	}()

	if !fm.sess.sendControlPacket(map[string]any{
		"type": "fs.get",
		"id":   dlID,
		"path": job.remotePath,
	}) {
		fm.updateTask(job.taskID, func(t *fmTransferTask) {
			t.Status = "error"
			t.Error = "控制通道未就绪"
		})
		return
	}

	// Wait for download completion or timeout (inactivity timeout handled via overall deadline).
	timer := time.NewTimer(15 * time.Minute)
	defer timer.Stop()
	select {
	case err := <-dl.doneCh:
		if err != nil {
			fm.updateTask(job.taskID, func(t *fmTransferTask) {
				t.Status = "error"
				t.Error = err.Error()
			})
		} else {
			fm.updateTask(job.taskID, func(t *fmTransferTask) {
				t.Status = "done"
				t.Pct = 100
				t.DestPath = dl.destPath
			})
		}
	case <-timer.C:
		fm.abortDownload(dlID, fmt.Errorf("下载超时"))
		fm.updateTask(job.taskID, func(t *fmTransferTask) {
			t.Status = "error"
			t.Error = "下载超时"
		})
	case <-fm.ctx.Done():
		fm.abortDownload(dlID, fmt.Errorf("会话已关闭"))
	}
}

func (fm *FileManager) abortDownload(dlID string, reason error) {
	fm.dlMu.Lock()
	dl := fm.activeDL[dlID]
	if dl != nil {
		if dl.file != nil {
			_ = dl.file.Close()
			dl.file = nil
		}
		if dl.tmpPath != "" {
			_ = os.Remove(dl.tmpPath)
			dl.tmpPath = ""
		}
		select {
		case dl.doneCh <- reason:
		default:
		}
	}
	fm.dlMu.Unlock()
}

// handleControlPacket consumes fs.* and file.ack packets routed from Session.handleControlText.
// Returns true if the packet was handled exclusively by FileManager.
func (fm *FileManager) handleControlPacket(raw []byte) bool {
	if fm == nil {
		return false
	}
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return false
	}
	switch head.Type {
	case "fs.list.res":
		var resp fmListResp
		if json.Unmarshal(raw, &resp) == nil {
			fm.listWaitMu.Lock()
			ch := fm.listWaitCh
			fm.listWaitMu.Unlock()
			if ch != nil {
				select {
				case ch <- resp:
				default:
				}
			}
		}
		return true

	case "fs.mkdir.res":
		var resp fmMkdirResp
		if json.Unmarshal(raw, &resp) == nil {
			fm.mkdirWaitMu.Lock()
			ch := fm.mkdirWaitCh
			fm.mkdirWaitMu.Unlock()
			if ch != nil {
				select {
				case ch <- resp:
				default:
				}
			}
		}
		return true

	case "file.ack":
		var pkt struct {
			ID    string `json:"id"`
			OK    bool   `json:"ok"`
			Path  string `json:"path"`
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &pkt) == nil && pkt.ID != "" {
			fm.ackMu.Lock()
			ch := fm.uploadAcks[pkt.ID]
			fm.ackMu.Unlock()
			if ch != nil {
				select {
				case ch <- fileAckMsg{OK: pkt.OK, Path: pkt.Path, Error: pkt.Error}:
				default:
				}
				return true
			}
		}
		return false

	case "fs.file.start":
		var pkt struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			Chunks int    `json:"chunks"`
		}
		if json.Unmarshal(raw, &pkt) != nil {
			return true
		}
		fm.dlMu.Lock()
		dl := fm.activeDL[pkt.ID]
		if dl != nil {
			if err := os.MkdirAll(dl.localDir, 0o755); err != nil {
				fm.dlMu.Unlock()
				fm.abortDownload(pkt.ID, err)
				return true
			}
			cleanName := sanitizeFMFilename(pkt.Name)
			dest := uniqueLocalPath(dl.localDir, cleanName)
			tmp := dest + ".xdesk.part"
			f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				fm.dlMu.Unlock()
				fm.abortDownload(pkt.ID, err)
				return true
			}
			dl.destPath = dest
			dl.tmpPath = tmp
			dl.file = f
			dl.size = pkt.Size
			dl.expected = pkt.Chunks
			dl.received = 0
			dl.written = 0
			fm.updateTask(dl.taskID, func(t *fmTransferTask) {
				t.Name = cleanName
				t.Size = pkt.Size
			})
		}
		fm.dlMu.Unlock()
		return true

	case "fs.file.chunk":
		var pkt struct {
			ID    string `json:"id"`
			Index int    `json:"index"`
			Data  string `json:"data"`
		}
		if json.Unmarshal(raw, &pkt) != nil {
			return true
		}
		fm.dlMu.Lock()
		dl := fm.activeDL[pkt.ID]
		if dl == nil || dl.file == nil {
			fm.dlMu.Unlock()
			return true
		}
		rawBytes, err := base64.StdEncoding.DecodeString(pkt.Data)
		if err != nil {
			fm.dlMu.Unlock()
			fm.abortDownload(pkt.ID, err)
			return true
		}
		if _, err := dl.file.Write(rawBytes); err != nil {
			fm.dlMu.Unlock()
			fm.abortDownload(pkt.ID, err)
			return true
		}
		dl.written += int64(len(rawBytes))
		dl.received++
		elapsed := time.Since(dl.startedAt).Seconds()
		var speed int64
		if elapsed > 0.05 {
			speed = int64(float64(dl.written) / elapsed)
		}
		pct := 0
		if dl.size > 0 {
			pct = int((dl.written * 100) / dl.size)
		}
		taskID := dl.taskID
		written := dl.written
		size := dl.size
		done := dl.received >= dl.expected
		if done {
			_ = dl.file.Close()
			dl.file = nil
			err = os.Rename(dl.tmpPath, dl.destPath)
			dl.tmpPath = ""
			select {
			case dl.doneCh <- err:
			default:
			}
		}
		fm.dlMu.Unlock()
		fm.updateTask(taskID, func(t *fmTransferTask) {
			t.Transferred = written
			t.Size = size
			t.Pct = pct
			t.SpeedBPS = speed
		})
		return true

	case "fs.file.ack":
		var pkt struct {
			ID    string `json:"id"`
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &pkt) == nil && !pkt.OK {
			errMsg := pkt.Error
			if errMsg == "" {
				errMsg = "远端读取文件失败"
			}
			fm.abortDownload(pkt.ID, fmt.Errorf("%s", errMsg))
		}
		return true
	}
	return false
}

func sanitizeFMFilename(name string) string {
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

func uniqueLocalPath(dir, name string) string {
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
