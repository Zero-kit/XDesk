package viewer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"xdesk/server/internal/messages"
	"xdesk/server/internal/stream"
)

func (fm *FileManager) workerLoop() {
	for {
		select {
		case <-fm.ctx.Done():
			return
		case job := <-fm.jobCh:
			if fm.isTaskCanceled(job.taskID) {
				if job.cleanupTmpDir != "" {
					_ = os.RemoveAll(job.cleanupTmpDir)
				}
				continue
			}
			if job.direction == "upload" {
				fm.runUploadJob(job)
			} else {
				fm.runDownloadJob(job)
			}
		}
	}
}

func zipLocalDirToTemp(dirPath string) (string, string, int64, error) {
	tmpDir, err := os.MkdirTemp("", "xdesk-up-")
	if err != nil {
		return "", "", 0, err
	}
	zipName := sanitizeFMFilename(filepath.Base(dirPath)) + ".zip"
	zipPath := filepath.Join(tmpDir, zipName)
	f, err := os.Create(zipPath)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", "", 0, err
	}
	zw := zip.NewWriter(f)
	const maxZipBytes = stream.MaxTransferFileBytes
	var totalWritten int64
	walkErr := filepath.Walk(dirPath, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(dirPath, p)
		if err != nil || rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if info.IsDir() {
			_, err := zw.Create(relSlash + "/")
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		totalWritten += info.Size()
		if totalWritten > maxZipBytes {
			return errors.New(Localized("文件夹总大小超过 512 MB 限制", "Folder exceeds the 512 MB limit"))
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = relSlash
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		src, err := os.Open(p)
		if err != nil {
			return nil
		}
		_, copyErr := io.Copy(w, src)
		_ = src.Close()
		return copyErr
	})
	closeZipErr := zw.Close()
	closeFileErr := f.Close()
	if walkErr != nil {
		_ = os.RemoveAll(tmpDir)
		return "", "", 0, walkErr
	}
	if closeZipErr != nil {
		_ = os.RemoveAll(tmpDir)
		return "", "", 0, closeZipErr
	}
	if closeFileErr != nil {
		_ = os.RemoveAll(tmpDir)
		return "", "", 0, closeFileErr
	}
	fi, err := os.Stat(zipPath)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", "", 0, err
	}
	return tmpDir, zipPath, fi.Size(), nil
}

func (fm *FileManager) runUploadJob(job fmJob) {
	if job.cleanupTmpDir != "" {
		defer os.RemoveAll(job.cleanupTmpDir)
	}
	jobCtx, jobCancel := context.WithCancel(fm.ctx)
	fm.cancelMu.Lock()
	fm.runningCancel[job.taskID] = jobCancel
	canceledNow := fm.canceled[job.taskID]
	fm.cancelMu.Unlock()
	defer func() {
		jobCancel()
		fm.cancelMu.Lock()
		delete(fm.runningCancel, job.taskID)
		fm.cancelMu.Unlock()
	}()
	if canceledNow {
		return
	}

	started := time.Now()
	fm.updateTask(job.taskID, func(t *fmTransferTask) {
		t.Status = "running"
		t.StartedAt = started.UnixMilli()
	})

	sendPath := job.localPath
	if job.isDir {
		tmpDir, zipPath, zipSize, err := zipLocalDirToTemp(job.localPath)
		if err != nil {
			fm.updateTask(job.taskID, func(t *fmTransferTask) {
				t.Status = "error"
				t.Error = err.Error()
			})
			return
		}
		defer os.RemoveAll(tmpDir)
		sendPath = zipPath
		fm.updateTask(job.taskID, func(t *fmTransferTask) {
			t.Size = zipSize
		})
	}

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

	_, err := fm.sess.SendFileToDirCtx(jobCtx, wireID, sendPath, job.remoteDir, func(sent, total int64) {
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
			if err == context.Canceled || fm.isTaskCanceled(job.taskID) {
				t.Status = "canceled"
				t.Error = Localized("已取消", "Cancelled")
			} else {
				t.Status = "error"
				t.Error = err.Error()
			}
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
	jobCtx, jobCancel := context.WithCancel(fm.ctx)
	fm.cancelMu.Lock()
	fm.runningCancel[job.taskID] = jobCancel
	canceledNow := fm.canceled[job.taskID]
	fm.cancelMu.Unlock()
	defer func() {
		jobCancel()
		fm.cancelMu.Lock()
		delete(fm.runningCancel, job.taskID)
		fm.cancelMu.Unlock()
	}()
	if canceledNow {
		return
	}

	started := time.Now()
	fm.updateTask(job.taskID, func(t *fmTransferTask) {
		t.Status = "running"
		t.StartedAt = started.UnixMilli()
	})

	rpSum := sha256.Sum256([]byte(job.remotePath))
	partPath := filepath.Join(job.localDir, fmt.Sprintf(".xdesk.%s.part", hex.EncodeToString(rpSum[:6])))
	var resumeOffset int64
	if job.remoteSize > 0 {
		if st, serr := os.Stat(partPath); serr == nil && !st.IsDir() && st.Size() > 0 && st.Size() < job.remoteSize {
			resumeOffset = (st.Size() / fileSendChunkBytes) * fileSendChunkBytes
		}
	}

	dlID := randomTransferID()
	dl := &activeDownload{
		taskID:    job.taskID,
		localDir:  job.localDir,
		partPath:  partPath,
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
		"type":   "fs.get",
		"id":     dlID,
		"path":   job.remotePath,
		"bin":    true,
		"offset": resumeOffset,
	}) {
		fm.updateTask(job.taskID, func(t *fmTransferTask) {
			t.Status = "error"
			t.Error = Localized("控制通道未就绪", "Control channel unavailable")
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
	case <-jobCtx.Done():
		fm.sess.sendControlPacket(map[string]any{"type": "fs.get.cancel", "id": dlID})
		fm.abortDownload(dlID, context.Canceled, fm.isTaskCanceled(job.taskID))
		fm.updateTask(job.taskID, func(t *fmTransferTask) {
			t.Status = "canceled"
			t.Error = Localized("已取消", "Cancelled")
		})
	case <-timer.C:
		fm.sess.sendControlPacket(map[string]any{"type": "fs.get.cancel", "id": dlID})
		fm.abortDownload(dlID, errors.New(Localized("下载超时", "Download timed out")), false)
		fm.updateTask(job.taskID, func(t *fmTransferTask) {
			t.Status = "error"
			t.Error = Localized("下载超时", "Download timed out")
		})
	}
}

func (fm *FileManager) abortDownload(dlID string, reason error, removePart bool) {
	fm.dlMu.Lock()
	dl := fm.activeDL[dlID]
	if dl != nil {
		if dl.file != nil {
			_ = dl.file.Close()
			dl.file = nil
		}
		if removePart && dl.tmpPath != "" {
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
func (fm *FileManager) handleDownloadChunkRaw(dlID string, rawBytes []byte) {
	fm.dlMu.Lock()
	dl := fm.activeDL[dlID]
	if dl == nil || dl.file == nil {
		fm.dlMu.Unlock()
		return
	}
	if _, err := dl.file.Write(rawBytes); err != nil {
		fm.dlMu.Unlock()
		fm.abortDownload(dlID, err, false)
		return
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
		tmpPath := dl.tmpPath
		destPath := dl.destPath
		expectedSHA := dl.expectedSHA
		dl.tmpPath = ""
		fm.dlMu.Unlock()
		var finalErr error
		if expectedSHA != "" {
			gotSHA, serr := computeLocalFileSHA256(tmpPath)
			if serr != nil || !strings.EqualFold(gotSHA, expectedSHA) {
				_ = os.Remove(tmpPath)
				finalErr = errors.New(Localized("SHA-256 校验失败，请重新下载", "SHA-256 verification failed. Download again"))
			}
		}
		if finalErr == nil {
			finalErr = os.Rename(tmpPath, destPath)
			if finalErr != nil {
				_ = os.Remove(tmpPath)
			}
		}
		select {
		case dl.doneCh <- finalErr:
		default:
		}
	} else {
		fm.dlMu.Unlock()
	}
	fm.updateTask(taskID, func(t *fmTransferTask) {
		t.Transferred = written
		t.Size = size
		t.Pct = pct
		t.SpeedBPS = speed
	})
}

func (fm *FileManager) handleControlPacket(raw []byte) bool {
	if fm == nil {
		return false
	}
	// Binary download chunk frame: [0x02][idLen:1][id:idLen][index:4 BE][rawBytes...]
	if len(raw) > 6 && raw[0] == 0x02 {
		idLen := int(raw[1])
		if len(raw) >= 2+idLen+4 {
			dlID := string(raw[2 : 2+idLen])
			_ = binary.BigEndian.Uint32(raw[2+idLen : 6+idLen])
			fm.handleDownloadChunkRaw(dlID, raw[6+idLen:])
		}
		return true
	}
	var head struct {
		messages.Fields
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return false
	}
	localError := func(fallback string) string {
		return messages.Text(head.ErrorCode, head.ErrorArgs, fallback, english.Load())
	}
	switch head.Type {
	case "fs.list.res":
		var resp fmListResp
		if json.Unmarshal(raw, &resp) == nil {
			resp.Error = localError(resp.Error)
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
			resp.Error = localError(resp.Error)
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

	case "fs.op.res":
		var resp fmMkdirResp
		if json.Unmarshal(raw, &resp) == nil {
			resp.Error = localError(resp.Error)
			fm.opWaitMu.Lock()
			ch := fm.opWaitCh
			fm.opWaitMu.Unlock()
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
				case ch <- fileAckMsg{OK: pkt.OK, Path: pkt.Path, Error: localError(pkt.Error)}:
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
			Offset int64  `json:"offset"`
			SHA256 string `json:"sha256"`
		}
		if json.Unmarshal(raw, &pkt) != nil {
			return true
		}
		fm.dlMu.Lock()
		dl := fm.activeDL[pkt.ID]
		if dl != nil {
			if err := os.MkdirAll(dl.localDir, 0o755); err != nil {
				fm.dlMu.Unlock()
				fm.abortDownload(pkt.ID, err, false)
				return true
			}
			cleanName := sanitizeFMFilename(pkt.Name)
			dest := uniqueLocalPath(dl.localDir, cleanName)
			tmp := dl.partPath
			if tmp == "" {
				tmp = dest + ".xdesk.part"
			}
			var f *os.File
			var err error
			offset := pkt.Offset
			if offset > 0 && offset < pkt.Size {
				f, err = os.OpenFile(tmp, os.O_CREATE|os.O_RDWR, 0o644)
				if err == nil {
					if terr := f.Truncate(offset); terr != nil {
						_ = f.Close()
						f = nil
						offset = 0
					} else if _, skerr := f.Seek(offset, io.SeekStart); skerr != nil {
						_ = f.Close()
						f = nil
						offset = 0
					}
				}
			}
			if f == nil {
				offset = 0
				f, err = os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
				if err != nil {
					fm.dlMu.Unlock()
					fm.abortDownload(pkt.ID, err, false)
					return true
				}
			}
			dl.destPath = dest
			dl.tmpPath = tmp
			dl.expectedSHA = strings.ToLower(strings.TrimSpace(pkt.SHA256))
			dl.file = f
			dl.size = pkt.Size
			dl.expected = pkt.Chunks
			dl.received = 0
			dl.written = offset
			pct := 0
			if pkt.Size > 0 && offset > 0 {
				pct = int((offset * 100) / pkt.Size)
			}
			fm.updateTask(dl.taskID, func(t *fmTransferTask) {
				t.Name = cleanName
				t.Size = pkt.Size
				t.Transferred = offset
				t.Pct = pct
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
		rawBytes, err := base64.StdEncoding.DecodeString(pkt.Data)
		if err != nil {
			fm.abortDownload(pkt.ID, err, false)
			return true
		}
		fm.handleDownloadChunkRaw(pkt.ID, rawBytes)
		return true

	case "fs.file.ack":
		var pkt struct {
			ID    string `json:"id"`
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &pkt) == nil && !pkt.OK {
			errMsg := localError(pkt.Error)
			if errMsg == "" {
				errMsg = Localized("远端读取文件失败", "Could not read remote file")
			}
			fm.abortDownload(pkt.ID, fmt.Errorf("%s", errMsg), false)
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
