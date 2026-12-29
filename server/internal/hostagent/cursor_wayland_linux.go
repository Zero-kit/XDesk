//go:build linux && !android && cgo

package hostagent

/*
#cgo CFLAGS: -I/usr/include/pipewire-0.3 -I/usr/include/spa-0.2
#cgo LDFLAGS: -ldl
#include "cursor_wayland_linux.h"
*/
import "C"

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"runtime"
	"strings"
	"unsafe"

	hostinput "xdesk/server/internal/hostagent/input"
)

const waylandCursorSupported = true

type pipewireCursor struct {
	watch    *C.struct_xdesk_cursor_watch
	current  C.struct_xdesk_cursor_sample
	revision uint32
	img      hostinput.CursorImage
}

func openWaylandCursor(fd *os.File, node uint32) waylandCursorWatch {
	if fd == nil || node == 0 || node == ^uint32(0) {
		return nil
	}
	var mutter C.int
	for _, desktop := range strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":") {
		if strings.EqualFold(desktop, "GNOME") {
			mutter = 1
			break
		}
	}
	w := C.xdesk_cursor_open(C.int(fd.Fd()), C.uint32_t(node), mutter)
	runtime.KeepAlive(fd)
	if w == nil {
		return nil
	}
	return &pipewireCursor{watch: w}
}
func (c *pipewireCursor) close() {
	C.xdesk_cursor_close(c.watch)
	c.watch = nil
}
func (c *pipewireCursor) read() hostinput.Observation {
	C.xdesk_cursor_read(c.watch, &c.current)
	return c.observation()
}

func (c *pipewireCursor) observation() hostinput.Observation {
	info := c.current.info
	sample := hostinput.Observation{CursorSample: hostinput.CursorSample{CursorShowing: true}}
	switch info.kind {
	case C.XD_NO_POINTER:
		return sample
	case C.XD_CURSOR_PENDING:
		sample.Missing = true
		return sample
	case C.XD_CURSOR_FAILED:
		sample.Lost = true
		return sample
	}
	sample.X, sample.Y = int(info.x), int(info.y)
	sample.Bounds = image.Rect(0, 0, int(info.width), int(info.height))
	sample.WarpTarget = sample.Bounds
	switch info.kind {
	case C.XD_POINTER_HIDDEN:
		sample.CursorShowing = false
	case C.XD_POINTER_TRANSPARENT:
		sample.Image.Empty = true
	case C.XD_POINTER_BITMAP:
		if c.revision != uint32(info.revision) {
			w, h := int(info.w), int(info.h)
			c.revision = uint32(info.revision)
			raw := unsafe.Slice((*byte)(unsafe.Pointer(&c.current.rgba[0])), w*h*4)
			im := &image.NRGBA{Pix: raw, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
			img := hostinput.CursorImage{HotX: int(info.hot_x), HotY: int(info.hot_y), W: w, H: h}
			var buf bytes.Buffer
			if png.Encode(&buf, im) == nil {
				img.Hash = hostinput.CursorImageHash(buf.Bytes(), img.HotX, img.HotY, w, h)
				img.PNG = base64.StdEncoding.EncodeToString(buf.Bytes())
			}
			c.img = img
		}
		sample.Image = c.img
	}
	return sample
}
