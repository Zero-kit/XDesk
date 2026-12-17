package hostagent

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
