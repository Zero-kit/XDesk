//go:build cgo && (darwin || (linux && !android))

package viewer

import "C"

import "xdesk/server/internal/viewer/viewport"

//export xdeskViewerCursorPoint
func xdeskViewerCursorPoint(x, y, width, height C.int, px, py *C.int) C.int {
	dx, dy, ok := viewport.CursorPoint(int(x), int(y), int(width), int(height))
	if !ok {
		return 0
	}
	*px, *py = C.int(dx), C.int(dy)
	return 1
}
