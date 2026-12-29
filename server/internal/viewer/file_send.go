package viewer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"xdesk/server/internal/stream"
)

const (
	maxViewerFileBytes = stream.MaxTransferFileBytes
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

func randomTransferID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "f_" + hex.EncodeToString(b[:])
}

func computeLocalFileSHA256(ctx context.Context, file io.Reader, size int64) (string, error) {
	hash := sha256.New()
	buffer := make([]byte, 256*1024)
	for size > 0 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := io.ReadFull(file, buffer[:min(int64(len(buffer)), size)])
		if err != nil {
			return "", err
		}
		_, _ = hash.Write(buffer[:n])
		size -= int64(n)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (s *Session) probeUploadOffset(ctx context.Context, upload *fileUpload, name, targetDir string, size int64, shaHex string) int64 {
	pkt := map[string]any{
		"type":   "file.probe",
		"id":     upload.id,
		"name":   name,
		"size":   size,
		"sha256": shaHex,
	}
	if dir := strings.TrimSpace(targetDir); dir != "" {
		pkt["dir"] = dir
	}
	if !s.sendControlPacket(pkt) {
		return 0
	}

	timer := time.NewTimer(1200 * time.Millisecond)
	defer timer.Stop()
	select {
	case off := <-upload.offset:
		if off > 0 && off < size && off%fileSendChunkBytes == 0 {
			return off
		}
		return 0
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

	f, err := openLocalUpload(clean)
	if err != nil {
		return id, fmt.Errorf(Localized("无法读取文件: %s", "Cannot read file: %s"), filepath.Base(clean))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf(Localized("无法读取文件: %s", "Cannot read file: %s"), filepath.Base(clean))
	}
	if info.IsDir() {
		return "", errors.New(Localized("暂不支持直接传输文件夹，请压缩后传输", "Compress folders before sending them"))
	}
	if !info.Mode().IsRegular() {
		return id, errors.New(Localized("仅支持传输常规文件", "Only regular files can be sent"))
	}
	size := info.Size()
	if size <= 0 {
		return "", fmt.Errorf(Localized("空文件无法传输: %s", "Cannot send an empty file: %s"), info.Name())
	}
	if size > maxViewerFileBytes {
		return "", fmt.Errorf(Localized("文件超过 %d MB 上限: %s", "File exceeds the %d MB limit: %s"), stream.MaxTransferFileMB, info.Name())
	}

	if id == "" {
		id = randomTransferID()
	}
	name := info.Name()

	if !stream.ValidTransferID(id) {
		return id, errors.New(Localized("文件传输标识无效", "Invalid file transfer ID"))
	}
	shaHex, err := computeLocalFileSHA256(ctx, f, size)
	if ctx.Err() != nil {
		return id, ctx.Err()
	}
	if err != nil {
		return id, fmt.Errorf(Localized("读取文件失败: %s", "File read failed: %s"), name)
	}
	if ctx.Err() != nil {
		return id, ctx.Err()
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
		offset = s.probeUploadOffset(ctx, upload, name, targetDir, size, shaHex)
	}
	if ctx.Err() != nil {
		return id, ctx.Err()
	}
	if !s.live(attempt) {
		return id, errors.New(Localized("会话已断开", "Session disconnected"))
	}

	current, err := f.Stat()
	if err != nil || current.Size() != size || !current.ModTime().Equal(info.ModTime()) {
		return id, fmt.Errorf(Localized("文件已修改: %s", "File changed before upload: %s"), name)
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return id, fmt.Errorf(Localized("定位文件偏移失败: %s", "Could not seek to upload offset: %s"), name)
	}

	remaining := size - offset
	chunks := int((remaining + fileSendChunkBytes - 1) / fileSendChunkBytes)

	startPkt := map[string]any{
		"type":   "file.start",
		"id":     id,
		"name":   name,
		"size":   size,
		"chunks": chunks,
		"offset": offset,
		"sha256": shaHex,
	}
	if dir := strings.TrimSpace(targetDir); dir != "" {
		startPkt["dir"] = dir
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

	buf := make([]byte, fileSendChunkBytes)
	sent := offset
	if onProgress != nil && offset > 0 {
		onProgress(sent, size)
	}
	lastPct := -1
	for idx := 0; idx < chunks; idx++ {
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
		n, readErr := io.ReadFull(f, buf[:min(int64(len(buf)), size-sent)])
		if readErr != nil {
			return id, fmt.Errorf(Localized("读取文件失败: %s", "File read failed: %s"), name)
		}
		if !s.live(attempt) || s.upload.Load() != upload {
			return id, errors.New(Localized("会话已断开", "Session disconnected"))
		}
		frame := stream.EncodeFileChunk(stream.FileChunkUpload, id, idx, buf[:n])
		if !s.sendControlRaw(frame) {
			return id, fmt.Errorf(Localized("传输中断: %s", "Transfer interrupted: %s"), name)
		}
		sent += int64(n)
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
