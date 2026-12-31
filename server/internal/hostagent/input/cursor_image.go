package input

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"image"
	"image/png"
	"sync"
)

// A single bitmap can describe several cursors with different click
// targets. Hash geometry as well as pixels before issuing a cache key.
func CursorImageHash(bitmap []byte, hotX, hotY, width, height int) string {
	var geometry [16]byte
	binary.LittleEndian.PutUint32(geometry[0:], uint32(hotX))
	binary.LittleEndian.PutUint32(geometry[4:], uint32(hotY))
	binary.LittleEndian.PutUint32(geometry[8:], uint32(width))
	binary.LittleEndian.PutUint32(geometry[12:], uint32(height))
	h := sha256.New()
	h.Write(bitmap)
	h.Write(geometry[:])
	var sum [sha256.Size]byte
	return hex.EncodeToString(h.Sum(sum[:0])[:8])
}

// CursorImage carries a PNG-encoded RGBA cursor bitmap and hotspot.
type CursorImage struct {
	PNG   string
	HotX  int
	HotY  int
	W     int
	H     int
	Hash  string
	Empty bool
}

// Reuse the compressor on cursor shape changes. No shared output buffer.
type cursorPNGPool struct{ pool sync.Pool }

func (p *cursorPNGPool) Get() *png.EncoderBuffer {
	buf, _ := p.pool.Get().(*png.EncoderBuffer)
	return buf
}

func (p *cursorPNGPool) Put(buf *png.EncoderBuffer) { p.pool.Put(buf) }

var cursorEncoder = png.Encoder{BufferPool: &cursorPNGPool{}}

// EncodePNG fills a new cursor, preserving a precomputed pixel hash on
// Windows and macOS. Linux uses the encoded PNG for its cache key.
func (c *CursorImage) EncodePNG(src image.Image) error {
	var buf bytes.Buffer
	if err := cursorEncoder.Encode(&buf, src); err != nil {
		return err
	}
	if c.Hash == "" {
		c.Hash = CursorImageHash(buf.Bytes(), c.HotX, c.HotY, c.W, c.H)
	}
	c.PNG = base64.StdEncoding.EncodeToString(buf.Bytes())
	return nil
}
