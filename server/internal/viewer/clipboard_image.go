package viewer

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"sync"
)

const (
	viewerClipImgMaxBytes  = 4 << 20 // 4 MiB PNG cap
	viewerClipImgChunkSize = 48 << 10
)

type viewerClipImageAssembler struct {
	mu       sync.Mutex
	id       string
	hash     string
	size     int
	expected int
	received int
	chunks   [][]byte
}

func (c *viewerClipImageAssembler) reset() {
	c.id = ""
	c.hash = ""
	c.size = 0
	c.expected = 0
	c.received = 0
	c.chunks = nil
}

func (c *viewerClipImageAssembler) start(id, hash string, size, chunks int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == "" || size <= 0 || size > viewerClipImgMaxBytes || chunks <= 0 || chunks > 256 {
		c.reset()
		return false
	}
	c.id = id
	c.hash = hash
	c.size = size
	c.expected = chunks
	c.received = 0
	c.chunks = make([][]byte, chunks)
	return true
}

func (c *viewerClipImageAssembler) addChunk(id string, index int, b64 string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == "" || id != c.id || index < 0 || index >= c.expected {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	if c.chunks[index] == nil {
		c.received++
	}
	c.chunks[index] = raw
	if c.received < c.expected {
		return nil, false
	}
	total := 0
	for _, ch := range c.chunks {
		total += len(ch)
	}
	if total <= 0 || total > viewerClipImgMaxBytes {
		c.reset()
		return nil, false
	}
	out := make([]byte, 0, total)
	for _, ch := range c.chunks {
		out = append(out, ch...)
	}
	sum := sha256.Sum256(out)
	gotHash := hex.EncodeToString(sum[:])
	wantHash := c.hash
	c.reset()
	if wantHash != "" && gotHash != wantHash {
		return nil, false
	}
	return out, true
}

// SendClipboardImage sends a PNG image (<= 4 MiB) to the remote host clipboard.
func (s *Session) SendClipboardImage(pngBytes []byte) bool {
	if active := s.routed(); active != s {
		return active.SendClipboardImage(pngBytes)
	}
	if !s.cfg.ClipboardEnabled || len(pngBytes) == 0 || len(pngBytes) > viewerClipImgMaxBytes {
		return false
	}
	sum := sha256.Sum256(pngBytes)
	hash := hex.EncodeToString(sum[:])
	chunks := (len(pngBytes) + viewerClipImgChunkSize - 1) / viewerClipImgChunkSize
	id := hash[:16]
	if !s.sendControlPacket(map[string]any{
		"type":   "clipboard.image.start",
		"id":     id,
		"hash":   hash,
		"size":   len(pngBytes),
		"chunks": chunks,
	}) {
		return false
	}
	for i := 0; i < chunks; i++ {
		lo := i * viewerClipImgChunkSize
		hi := min(lo+viewerClipImgChunkSize, len(pngBytes))
		if !s.sendControlPacket(map[string]any{
			"type":  "clipboard.image.chunk",
			"id":    id,
			"index": i,
			"data":  base64.StdEncoding.EncodeToString(pngBytes[lo:hi]),
		}) {
			return false
		}
	}
	return true
}
