package input

import "testing"

func TestCursorCacheKeyIncludesHotspot(t *testing.T) {
	data := []byte{0xaa, 0xcc}
	base := CursorImageHash(data, 0, 0, 2, 1)
	if len(base) != 16 || base != CursorImageHash(data, 0, 0, 2, 1) {
		t.Fatal("unstable key")
	}
	for _, other := range []string{
		CursorImageHash(data, 1, 0, 2, 1),
		CursorImageHash(data, 0, 1, 2, 1),
		CursorImageHash(data, 0, 0, 1, 2),
		CursorImageHash([]byte{0xaa, 0xcf}, 0, 0, 2, 1),
	} {
		if other == base {
			t.Fatal("distinct cursor images shared a cache key")
		}
	}
}
