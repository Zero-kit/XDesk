package hostagent

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// A single bitmap can describe several cursors with different click
// targets. Hash geometry as well as pixels before issuing a cache key.
func cursorImageHash(bitmap []byte, hotX, hotY, width, height int) string {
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
