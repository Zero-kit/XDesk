package viewer

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxViewerFileBytes = 512 * 1024 * 1024 // 512 MiB (matches hostagent maxTransferFileBytes)
	fileSendChunkBytes = 32 * 1024         // 32 KiB raw per chunk
)

var fileSendMu sync.Mutex

func randomTransferID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "f_" + hex.EncodeToString(b[:])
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

// SendFile streams a local file to the remote host's default Downloads/XDesk directory.
func (s *Session) SendFile(filePath string) {
	if _, err := s.SendFileToDir("", filePath, "", nil); err != nil {
		s.notifyTransientStatus(err.Error(), 3*time.Second)
	}
}

// SendFileToDir streams a local file to a specific remote directory (or default Downloads/XDesk when targetDir == "").
func (s *Session) SendFileToDir(id, filePath, targetDir string, onProgress func(sent, total int64)) (string, error) {
	return s.SendFileToDirCtx(context.Background(), id, filePath, targetDir, onProgress)
}

// SendFileToDirCtx streams a local file with cancellation and zero-overhead binary chunk support.
func (s *Session) SendFileToDirCtx(ctx context.Context, id, filePath, targetDir string, onProgress func(sent, total int64)) (string, error) {
	clean := strings.TrimSpace(filePath)
	if clean == "" {
		return "", fmt.Errorf("文件路径为空")
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", fmt.Errorf("无法读取文件: %s", filepath.Base(clean))
	}
	if info.IsDir() {
		return "", fmt.Errorf("暂不支持直接传输文件夹，请压缩后传输")
	}
	size := info.Size()
	if size <= 0 {
		return "", fmt.Errorf("空文件无法传输: %s", info.Name())
	}
	if size > maxViewerFileBytes {
		return "", fmt.Errorf("文件超过 512 MB 上限: %s", info.Name())
	}

	// Serialize file transfers because hostagent tracks one active fileReceiver per session.
	fileSendMu.Lock()
	defer fileSendMu.Unlock()

	if ctx != nil && ctx.Err() != nil {
		return id, ctx.Err()
	}

	f, err := os.Open(clean)
	if err != nil {
		return "", fmt.Errorf("打开文件失败: %s", info.Name())
	}
	defer f.Close()

	chunks := int((size + fileSendChunkBytes - 1) / fileSendChunkBytes)
	if id == "" {
		id = randomTransferID()
	}
	name := info.Name()

	startPkt := map[string]any{
		"type":   "file.start",
		"id":     id,
		"name":   name,
		"size":   size,
		"chunks": chunks,
	}
	if dir := strings.TrimSpace(targetDir); dir != "" {
		startPkt["dir"] = dir
	}
	if !s.sendControlPacket(startPkt) {
		return "", fmt.Errorf("控制通道未就绪，文件发送失败")
	}

	if onProgress == nil && s.cb.OnStatus != nil {
		s.cb.OnStatus(fmt.Sprintf("正在传输 %s…", name))
	}

	useBinary := s.hostBinFile.Load() && len(id) > 0 && len(id) < 255
	buf := make([]byte, fileSendChunkBytes)
	var sent int64
	lastPct := -1
	for idx := 0; idx < chunks; idx++ {
		if ctx != nil && ctx.Err() != nil {
			s.sendControlPacket(map[string]any{"type": "file.cancel", "id": id})
			return id, context.Canceled
		}
		if s.ctx != nil && s.ctx.Err() != nil {
			return id, fmt.Errorf("会话已断开")
		}
		n, readErr := io.ReadFull(f, buf)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return id, fmt.Errorf("读取文件失败: %s", name)
		}
		if n == 0 {
			break
		}
		var ok bool
		if useBinary {
			frame := make([]byte, 6+len(id)+n)
			frame[0] = 0x01
			frame[1] = byte(len(id))
			copy(frame[2:2+len(id)], id)
			binary.BigEndian.PutUint32(frame[2+len(id):6+len(id)], uint32(idx))
			copy(frame[6+len(id):], buf[:n])
			ok = s.sendControlRaw(frame)
		} else {
			ok = s.sendControlPacket(map[string]any{
				"type":  "file.chunk",
				"id":    id,
				"index": idx,
				"data":  base64.StdEncoding.EncodeToString(buf[:n]),
			})
		}
		if !ok {
			return id, fmt.Errorf("传输中断: %s", name)
		}
		sent += int64(n)
		if onProgress != nil {
			onProgress(sent, size)
		} else {
			pct := ((idx + 1) * 100) / chunks
			if pct != lastPct && (pct%10 == 0 || idx == chunks-1) {
				lastPct = pct
				if s.cb.OnStatus != nil {
					s.cb.OnStatus(fmt.Sprintf("正在传输 %s (%d%%)…", name, pct))
				}
			}
		}
		if idx%8 == 7 {
			time.Sleep(2 * time.Millisecond)
		}
	}
	return id, nil
}
