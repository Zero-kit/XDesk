package viewer

import (
	"crypto/rand"
	"encoding/base64"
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
	fileSendChunkBytes = 32 * 1024        // 32 KiB raw per chunk (<= 1600 chunks for 50 MiB)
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

// SendFile streams a local file to the remote host over the active control channel
// using the same file.start / file.chunk protocol as the Web client.
func (s *Session) SendFile(filePath string) {
	clean := strings.TrimSpace(filePath)
	if clean == "" {
		return
	}
	info, err := os.Stat(clean)
	if err != nil {
		s.notifyTransientStatus("无法读取文件: "+filepath.Base(clean), 3*time.Second)
		return
	}
	if info.IsDir() {
		s.notifyTransientStatus("暂不支持直接拖拽文件夹，请压缩后传输", 3*time.Second)
		return
	}
	size := info.Size()
	if size <= 0 {
		s.notifyTransientStatus("空文件无法传输: "+info.Name(), 3*time.Second)
		return
	}
	if size > maxViewerFileBytes {
		s.notifyTransientStatus("文件超过 512 MB 上限: "+info.Name(), 3*time.Second)
		return
	}

	// Serialize file transfers because hostagent tracks one active fileReceiver per session.
	fileSendMu.Lock()
	defer fileSendMu.Unlock()

	f, err := os.Open(clean)
	if err != nil {
		s.notifyTransientStatus("打开文件失败: "+info.Name(), 3*time.Second)
		return
	}
	defer f.Close()

	chunks := int((size + fileSendChunkBytes - 1) / fileSendChunkBytes)
	id := randomTransferID()
	name := info.Name()

	if !s.sendControlPacket(map[string]any{
		"type":   "file.start",
		"id":     id,
		"name":   name,
		"size":   size,
		"chunks": chunks,
	}) {
		s.notifyTransientStatus("控制通道未就绪，文件发送失败", 3*time.Second)
		return
	}

	if s.cb.OnStatus != nil {
		s.cb.OnStatus(fmt.Sprintf("正在传输 %s…", name))
	}

	buf := make([]byte, fileSendChunkBytes)
	lastPct := -1
	for idx := 0; idx < chunks; idx++ {
		if s.ctx.Err() != nil {
			return
		}
		n, readErr := io.ReadFull(f, buf)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			s.notifyTransientStatus("读取文件失败: "+name, 3*time.Second)
			return
		}
		if n == 0 {
			break
		}
		if !s.sendControlPacket(map[string]any{
			"type":  "file.chunk",
			"id":    id,
			"index": idx,
			"data":  base64.StdEncoding.EncodeToString(buf[:n]),
		}) {
			s.notifyTransientStatus("传输中断: "+name, 3*time.Second)
			return
		}
		pct := ((idx + 1) * 100) / chunks
		if pct != lastPct && (pct%10 == 0 || idx == chunks-1) {
			lastPct = pct
			if s.cb.OnStatus != nil {
				s.cb.OnStatus(fmt.Sprintf("正在传输 %s (%d%%)…", name, pct))
			}
		}
		if idx%8 == 7 {
			time.Sleep(2 * time.Millisecond)
		}
	}
}
