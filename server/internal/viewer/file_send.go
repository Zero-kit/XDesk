package viewer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/upload"
)

const (
	fileSendChunkBytes = stream.FileChunkBytes
	fileAckTimeout     = 90 * time.Second
)

type fileUpload struct {
	id     string
	offset chan int64
	ack    chan uploadResult
}

type uploadResult struct {
	path string
	err  error
}

func (s *Session) stopUpload() *fileUpload {
	upload := s.upload.Swap(nil)
	if upload != nil {
		upload.finish("", errors.New(Localized("会话已断开", "Session disconnected")))
	}
	return upload
}

func (u *fileUpload) finish(path string, err error) {
	select {
	case u.ack <- uploadResult{path, err}:
	default:
	}
}

// Select and pin the route under the same lock that sends stream.standby.
// A queued upload must use whichever transport is active when it starts.
func (s *Session) beginUpload(upload *fileUpload) *Session {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	active := s.routed()
	active.lifecycleMu.Lock()
	defer active.lifecycleMu.Unlock()
	if active.closing.Load() {
		return nil
	}
	active.upload.Store(upload)
	return active
}

func (s *Session) probeUploadOffset(ctx context.Context, txn *fileUpload, src *upload.Source, targetDir string) int64 {
	pkt := src.Probe(txn.id, targetDir)
	if !s.sendControlPacket(pkt) {
		return 0
	}

	timer := time.NewTimer(1200 * time.Millisecond)
	defer timer.Stop()
	select {
	case off := <-txn.offset:
		return src.Resume(off)
	case <-timer.C:
		return 0
	case <-ctx.Done():
		return 0
	case <-s.ctx.Done():
		return 0
	}
}

// SendFile streams a local file to the remote host's default Downloads/XDesk directory.
func (s *Session) SendFile(filePath string) {
	if s.ViewOnly() {
		return
	}
	if _, err := s.SendFileToDir("", filePath, "", nil); err != nil {
		s.notifyTransientStatus(err.Error(), 3*time.Second)
	}
}

// SendFileToDir streams a local file to a specific remote directory (or default Downloads/XDesk when targetDir == "").
func (s *Session) SendFileToDir(id, filePath, targetDir string, onProgress func(sent, total int64)) (string, error) {
	return s.SendFileToDirCtx(context.Background(), id, filePath, targetDir, onProgress)
}

// SendFileToDirCtx returns success after the host verifies and saves the file.
func (s *Session) SendFileToDirCtx(ctx context.Context, id, filePath, targetDir string, onProgress func(sent, total int64)) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.lifecycleMu.Lock()
	sessionCtx := s.ctx
	s.lifecycleMu.Unlock()
	if sessionCtx == nil || s.closing.Load() || sessionCtx.Err() != nil {
		return id, errors.New(Localized("会话已断开", "Session disconnected"))
	}
	transferCtx, stopTransfer := context.WithCancel(ctx)
	defer stopTransfer()
	stopOnClose := context.AfterFunc(sessionCtx, stopTransfer)
	defer stopOnClose()
	ctx = transferCtx
	clean := strings.TrimSpace(filePath)
	if clean == "" {
		return "", errors.New(Localized("文件路径为空", "Empty file path"))
	}

	// Serialize file transfers because hostagent tracks one active fileReceiver per session.
	gate := s.uploadGate
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return id, ctx.Err()
	case <-s.ctx.Done():
		return id, s.ctx.Err()
	}
	if ctx.Err() != nil {
		return id, ctx.Err()
	}
	if s.ctx.Err() != nil {
		return id, s.ctx.Err()
	}

	src, err := upload.Open(clean)
	if err != nil {
		switch err {
		case upload.ErrDirectory:
			return "", errors.New(Localized("暂不支持直接传输文件夹，请压缩后传输", "Compress folders before sending them"))
		case upload.ErrNotRegular:
			return id, errors.New(Localized("仅支持传输常规文件", "Only regular files can be sent"))
		case upload.ErrEmpty:
			return "", fmt.Errorf(Localized("空文件无法传输: %s", "Cannot send an empty file: %s"), filepath.Base(clean))
		case upload.ErrLimit:
			return "", fmt.Errorf(Localized("文件超过 %d MB 上限: %s", "File exceeds the %d MB limit: %s"), stream.MaxTransferFileMB, filepath.Base(clean))
		default:
			return id, fmt.Errorf(Localized("无法读取文件: %s", "Cannot read file: %s"), filepath.Base(clean))
		}
	}
	defer src.Close()
	name, size := src.Name(), src.Size()
	if id == "" {
		id = upload.NewID()
	}
	if !stream.ValidTransferID(id) {
		return id, errors.New(Localized("文件传输标识无效", "Invalid file transfer ID"))
	}
	err = src.Hash(ctx)
	if ctx.Err() != nil {
		return id, ctx.Err()
	}
	if err != nil {
		return id, fmt.Errorf(Localized("读取文件失败: %s", "File read failed: %s"), name)
	}
	upload := &fileUpload{id: id, offset: make(chan int64, 1), ack: make(chan uploadResult, 1)}
	s = s.beginUpload(upload)
	if s == nil {
		return id, errors.New(Localized("会话已断开", "Session disconnected"))
	}
	defer s.upload.CompareAndSwap(upload, nil)
	attempt := s.attempt.Load()
	var offset int64
	if size > fileSendChunkBytes {
		offset = s.probeUploadOffset(ctx, upload, src, targetDir)
	}
	if ctx.Err() != nil {
		return id, ctx.Err()
	}
	if !s.live(attempt) {
		return id, errors.New(Localized("会话已断开", "Session disconnected"))
	}

	startPkt, chunks, err := src.Start(id, targetDir, offset)
	if err != nil {
		return id, fmt.Errorf(Localized("文件已修改: %s", "File changed before upload: %s"), name)
	}
	if !s.sendControlPacket(startPkt) {
		return "", errors.New(Localized("控制通道未就绪，文件发送失败", "Control channel unavailable. Could not send file"))
	}

	committed := false
	defer func() {
		if !committed && s.live(attempt) && s.upload.Load() == upload {
			s.sendControlPacket(map[string]any{"type": "file.cancel", "id": id})
		}
	}()

	if onProgress == nil && s.cb.OnStatus != nil {
		if offset > 0 {
			s.cb.OnStatus(fmt.Sprintf(Localized("断点续传 %s…", "Resuming %s…"), name))
		} else {
			s.cb.OnStatus(fmt.Sprintf(Localized("正在传输 %s…", "Transferring %s…"), name))
		}
	}

	sent := offset
	if onProgress != nil && offset > 0 {
		onProgress(sent, size)
	}
	lastPct := -1
	for sent < size {
		select {
		case <-ctx.Done():
			return id, ctx.Err()
		case <-s.ctx.Done():
			return id, errors.New(Localized("会话已断开", "Session disconnected"))
		case result := <-upload.ack:
			if result.err == nil {
				result.err = errors.New(Localized("文件传输确认过早", "Premature file acknowledgement"))
			}
			return id, result.err
		default:
		}
		idx, data, readErr := chunks.Next()
		if readErr != nil {
			return id, fmt.Errorf(Localized("读取文件失败: %s", "File read failed: %s"), name)
		}
		if !s.live(attempt) || s.upload.Load() != upload {
			return id, errors.New(Localized("会话已断开", "Session disconnected"))
		}
		frame := stream.EncodeFileChunk(stream.FileChunkUpload, id, idx, data)
		if !s.sendControlRaw(frame) {
			return id, fmt.Errorf(Localized("传输中断: %s", "Transfer interrupted: %s"), name)
		}
		sent += int64(len(data))
		if onProgress != nil {
			onProgress(sent, size)
		} else if sent == size && s.cb.OnStatus != nil {
			s.cb.OnStatus(fmt.Sprintf(Localized("等待远端确认 %s…", "Waiting for remote confirmation of %s…"), name))
		} else {
			pct := int((sent * 100) / size)
			if pct != lastPct && pct%10 == 0 {
				lastPct = pct
				if s.cb.OnStatus != nil {
					s.cb.OnStatus(fmt.Sprintf(Localized("正在传输 %s (%d%%)…", "Transferring %s (%d%%)…"), name, pct))
				}
			}
		}
		if idx%8 == 7 && sent < size {
			time.Sleep(2 * time.Millisecond)
		}
	}
	// A successful write only puts the last chunk on the wire. Keep standby
	// blocked until the host has drained its file queue and committed the file.
	timer := time.NewTimer(fileAckTimeout)
	defer timer.Stop()
	select {
	case result := <-upload.ack:
		if result.err != nil {
			return id, result.err
		}
		msg := Localized("文件已发送至远端 Downloads/XDesk", "File sent to Downloads/XDesk on remote device")
		if result.path != "" {
			msg = Localized("已发送至远端: ", "Sent to remote device: ") + result.path
		}
		committed = true
		s.notifyTransientStatus(msg, 3*time.Second)
		return id, nil
	case <-ctx.Done():
		return id, ctx.Err()
	case <-s.ctx.Done():
		return id, errors.New(Localized("会话已断开", "Session disconnected"))
	case <-timer.C:
		return id, errors.New(Localized("等待远端确认文件传输超时", "Timed out waiting for file acknowledgement"))
	}
}
