package viewer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"xdesk/server/internal/stream"
)

const (
	maxViewerFileBytes = stream.MaxTransferFileBytes
	fileSendChunkBytes = stream.FileChunkBytes
)

var fileSendMu sync.Mutex

func randomTransferID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "f_" + hex.EncodeToString(b[:])
}

func computeLocalFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Session) notifyTransientStatus(msg string, clearAfter time.Duration) {
	if s.cb.OnStatus == nil {
		return
	}
	s.cb.OnStatus(msg)
	if clearAfter > 0 {
		go func() {
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(clearAfter):
				if s.gotFirstFrame.Load() && s.cb.OnStatus != nil {
					s.cb.OnStatus("")
				}
			}
		}()
	}
}

func (s *Session) probeUploadOffset(ctx context.Context, id, name, targetDir string, size int64, shaHex string) int64 {
	if shaHex == "" {
		return 0
	}
	ch := make(chan int64, 1)
	s.probeMu.Lock()
	if s.probeWaiters == nil {
		s.probeWaiters = make(map[string]chan int64)
	}
	s.probeWaiters[id] = ch
	s.probeMu.Unlock()
	defer func() {
		s.probeMu.Lock()
		delete(s.probeWaiters, id)
		s.probeMu.Unlock()
	}()

	pkt := map[string]any{
		"type":   "file.probe",
		"id":     id,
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
	case off := <-ch:
		if off > 0 && off < size {
			return off
		}
		return 0
	case <-timer.C:
		return 0
	case <-ctx.Done():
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

// SendFileToDirCtx streams a local file with resumable offset probing, SHA-256 verification, cancellation, and binary chunk support.
func (s *Session) SendFileToDirCtx(ctx context.Context, id, filePath, targetDir string, onProgress func(sent, total int64)) (string, error) {
	if active := s.routed(); active != s {
		return active.SendFileToDirCtx(ctx, id, filePath, targetDir, onProgress)
	}
	s.fileSending.Add(1)
	defer s.fileSending.Add(-1)
	clean := strings.TrimSpace(filePath)
	if clean == "" {
		return "", errors.New(Localized("文件路径为空", "Empty file path"))
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", fmt.Errorf(Localized("无法读取文件: %s", "Cannot read file: %s"), filepath.Base(clean))
	}
	if info.IsDir() {
		return "", errors.New(Localized("暂不支持直接传输文件夹，请压缩后传输", "Compress folders before sending them"))
	}
	size := info.Size()
	if size <= 0 {
		return "", fmt.Errorf(Localized("空文件无法传输: %s", "Cannot send an empty file: %s"), info.Name())
	}
	if size > maxViewerFileBytes {
		return "", fmt.Errorf(Localized("文件超过 %d MB 上限: %s", "File exceeds the %d MB limit: %s"), stream.MaxTransferFileMB, info.Name())
	}

	// Serialize file transfers because hostagent tracks one active fileReceiver per session.
	fileSendMu.Lock()
	defer fileSendMu.Unlock()

	if ctx != nil && ctx.Err() != nil {
		return id, ctx.Err()
	}

	if id == "" {
		id = randomTransferID()
	}
	name := info.Name()

	shaHex, _ := computeLocalFileSHA256(clean)
	if ctx != nil && ctx.Err() != nil {
		return id, ctx.Err()
	}

	var offset int64
	if size >= fileSendChunkBytes*4 && shaHex != "" {
		probeCtx := ctx
		if probeCtx == nil {
			probeCtx = context.Background()
		}
		offset = s.probeUploadOffset(probeCtx, id, name, targetDir, size, shaHex)
	}

	f, err := os.Open(clean)
	if err != nil {
		return "", fmt.Errorf(Localized("打开文件失败: %s", "Cannot open file: %s"), info.Name())
	}
	defer f.Close()

	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			offset = 0
			_, _ = f.Seek(0, io.SeekStart)
		}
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
		if ctx != nil && ctx.Err() != nil {
			s.sendControlPacket(map[string]any{"type": "file.cancel", "id": id})
			return id, context.Canceled
		}
		if s.ctx != nil && s.ctx.Err() != nil {
			return id, errors.New(Localized("会话已断开", "Session disconnected"))
		}
		n, readErr := io.ReadFull(f, buf)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return id, fmt.Errorf(Localized("读取文件失败: %s", "File read failed: %s"), name)
		}
		if n == 0 {
			break
		}
		frame := make([]byte, 6+len(id)+n)
		frame[0] = 0x01
		frame[1] = byte(len(id))
		copy(frame[2:2+len(id)], id)
		binary.BigEndian.PutUint32(frame[2+len(id):6+len(id)], uint32(idx))
		copy(frame[6+len(id):], buf[:n])
		if !s.sendControlRaw(frame) {
			return id, fmt.Errorf(Localized("传输中断: %s", "Transfer interrupted: %s"), name)
		}
		sent += int64(n)
		if onProgress != nil {
			onProgress(sent, size)
		} else {
			pct := int((sent * 100) / size)
			if pct != lastPct && (pct%10 == 0 || idx == chunks-1) {
				lastPct = pct
				if s.cb.OnStatus != nil {
					s.cb.OnStatus(fmt.Sprintf(Localized("正在传输 %s (%d%%)…", "Transferring %s (%d%%)…"), name, pct))
				}
			}
		}
		if idx%8 == 7 {
			time.Sleep(2 * time.Millisecond)
		}
	}
	return id, nil
}
