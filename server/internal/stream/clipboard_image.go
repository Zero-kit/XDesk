package stream

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sync"
)

const (
	MaxClipboardImage = 4 << 20
	// JSON + 48 KiB of base64 fits a 64 KiB DataChannel message.
	ClipboardImageChunk = 36 << 10
)

func SendClipboardImage(png []byte, hash string, send func([]byte) bool) bool {
	if len(png) == 0 || len(png) > MaxClipboardImage {
		return false
	}
	if hash == "" {
		sum := sha256.Sum256(png)
		hash = hex.EncodeToString(sum[:])
	}
	if len(hash) != sha256.Size*2 {
		return false
	}
	id := hash[:16]
	chunks := (len(png) + ClipboardImageChunk - 1) / ClipboardImageChunk
	start, _ := json.Marshal(map[string]any{"type": "clipboard.image.start", "id": id, "hash": hash, "size": len(png), "chunks": chunks})
	if !send(start) {
		return false
	}
	for i := 0; i < chunks; i++ {
		offset := i * ClipboardImageChunk
		// json.Marshal encodes []byte directly, avoiding an intermediate base64 string.
		b, _ := json.Marshal(struct {
			Type  string `json:"type"`
			ID    string `json:"id"`
			Index int    `json:"index"`
			Data  []byte `json:"data"`
		}{"clipboard.image.chunk", id, i, png[offset:min(offset+ClipboardImageChunk, len(png))]})
		if !send(b) {
			return false
		}
	}
	return true
}

// Clipboard images travel on ordered control streams. Decode once into a
// bounded buffer. A bad or missing chunk invalidates the whole image.
type ClipboardImageAssembler struct {
	mu       sync.Mutex
	id, hash string
	next     int
	buf      []byte
}

func (c *ClipboardImageAssembler) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reset()
}

func (c *ClipboardImageAssembler) reset() {
	c.id, c.hash, c.next, c.buf = "", "", 0, nil
}

func (c *ClipboardImageAssembler) Start(id, hash string, size, chunks int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reset()
	if id == "" || len(id) > 128 || len(hash) != 64 || size <= 0 || size > MaxClipboardImage || chunks != (size+ClipboardImageChunk-1)/ClipboardImageChunk {
		return false
	}
	c.id, c.hash, c.buf = id, hash, make([]byte, size, size+2)
	return true
}

func (c *ClipboardImageAssembler) Add(id string, index int, b64 string) ([]byte, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == "" || id != c.id {
		return nil, "", false
	}
	offset := c.next * ClipboardImageChunk
	n := min(ClipboardImageChunk, len(c.buf)-offset)
	if index != c.next || len(b64) != base64.StdEncoding.EncodedLen(n) {
		c.reset()
		return nil, "", false
	}
	if decoded, err := base64.StdEncoding.Decode(c.buf[offset:offset+base64.StdEncoding.DecodedLen(len(b64))], []byte(b64)); err != nil || decoded != n {
		c.reset()
		return nil, "", false
	}
	c.next++
	if offset+n < len(c.buf) {
		return nil, "", false
	}
	defer c.reset()
	sum := sha256.Sum256(c.buf)
	hash := hex.EncodeToString(sum[:])
	if c.hash != hash {
		return nil, "", false
	}
	return c.buf, hash, true
}
