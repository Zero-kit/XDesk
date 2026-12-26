//go:build cgo && (darwin || (linux && !android))

package viewer

import "C"

//export xdeskViewerCursorPoint
func xdeskViewerCursorPoint(x, y, width, height C.int, px, py *C.int) C.int {
	dx, dy, ok := cursorPoint(int(x), int(y), int(width), int(height))
	if !ok {
		return 0
	}
	*px, *py = C.int(dx), C.int(dy)
	return 1
}
