package viewer

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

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
		writeJSON(w, http.StatusOK, fmListResp{Path: reqPath, Error: Localized("控制通道未就绪，请等待连接恢复", "Control channel unavailable. Wait for reconnection")})
		return
	}

	select {
	case resp := <-ch:
		writeJSON(w, http.StatusOK, resp)
	case <-time.After(10 * time.Second):
		writeJSON(w, http.StatusOK, fmListResp{Path: reqPath, Error: Localized("读取远端目录超时", "Remote directory request timed out")})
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
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: Localized("参数错误", "Invalid arguments")})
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
		writeJSON(w, http.StatusOK, fmMkdirResp{OK: false, Error: Localized("控制通道未就绪", "Control channel unavailable")})
		return
	}

	select {
	case resp := <-ch:
		writeJSON(w, http.StatusOK, resp)
	case <-time.After(5 * time.Second):
		writeJSON(w, http.StatusOK, fmMkdirResp{OK: false, Error: Localized("远端创建文件夹超时（被控端可能需升级到最新版本）", "Remote folder creation timed out. The host may need an update")})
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
		return fmMkdirResp{OK: false, Error: Localized("控制通道未就绪", "Control channel unavailable")}
	}
	select {
	case resp := <-ch:
		return resp
	case <-time.After(8 * time.Second):
		return fmMkdirResp{OK: false, Error: timeoutMsg}
	case <-r.Context().Done():
		return fmMkdirResp{OK: false, Error: Localized("请求已取消", "Request cancelled")}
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
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: Localized("参数错误", "Invalid arguments")})
		return
	}
	resp := fm.sendRemoteOp(r, map[string]any{
		"type": "fs.delete",
		"path": strings.TrimSpace(req.Path),
	}, Localized("远端删除超时（被控端可能需升级到最新版本）", "Remote deletion timed out. The host may need an update"))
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
		writeJSON(w, http.StatusBadRequest, fmMkdirResp{OK: false, Error: Localized("参数错误", "Invalid arguments")})
		return
	}
	resp := fm.sendRemoteOp(r, map[string]any{
		"type":     "fs.rename",
		"path":     strings.TrimSpace(req.Path),
		"new_name": strings.TrimSpace(req.NewName),
	}, Localized("远端重命名超时（被控端可能需升级到最新版本）", "Remote rename timed out. The host may need an update"))
	writeJSON(w, http.StatusOK, resp)
}
