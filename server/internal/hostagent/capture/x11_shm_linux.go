//go:build linux && !android

package capture

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shm"
	"github.com/jezek/xgb/xproto"
	"golang.org/x/sys/unix"
)

// The encoder consumes each frame synchronously before the next GetImage.
// Only send SysV identifiers to a local display, never a TCP/forwarded one.
type x11Frames struct {
	conn   *xgb.Conn
	root   xproto.Drawable
	w, h   uint16
	seg    shm.Seg
	pixels []byte
}

func (x *x11Frames) attach() error {
	if err := shm.Init(x.conn); err != nil {
		return err
	}
	seg, err := shm.NewSegId(x.conn)
	if err != nil {
		return err
	}
	size := int(x.w) * int(x.h) * 4
	id, err := unix.SysvShmGet(unix.IPC_PRIVATE, size, unix.IPC_CREAT|0600)
	if err != nil {
		return err
	}
	data, err := unix.SysvShmAttach(id, 0, 0)
	// Linux allows a second attach after IPC_RMID while our mapping is
	// alive. A crash or a rejected X request cannot strand a named segment.
	_, removeErr := unix.SysvShmCtl(id, unix.IPC_RMID, nil)
	if err != nil {
		return err
	}
	if removeErr != nil {
		_ = unix.SysvShmDetach(data)
		return removeErr
	}
	if err := shm.AttachChecked(x.conn, seg, uint32(id), false).Check(); err != nil {
		_ = unix.SysvShmDetach(data)
		return err
	}
	x.seg, x.pixels = seg, data
	return nil
}

func (x *x11Frames) open() {
	if !strings.HasPrefix(os.Getenv("DISPLAY"), ":") || os.Getenv("XDESK_X11_SHM") == "0" {
		return
	}
	if err := x.attach(); err != nil {
		log.Printf("[capture] MIT-SHM unavailable, using X11 GetImage: %v", err)
	}
}

func (x *x11Frames) close() {
	if x.pixels == nil {
		return
	}
	_ = shm.DetachChecked(x.conn, x.seg).Check()
	_ = unix.SysvShmDetach(x.pixels)
	x.pixels = nil
}

func (x *x11Frames) read() ([]byte, error) {
	if x.pixels != nil {
		reply, err := shm.GetImage(x.conn, x.root, 0, 0, x.w, x.h, 0xffffffff, xproto.ImageFormatZPixmap, x.seg, 0).Reply()
		if err == nil && reply != nil && reply.Depth == 24 && int(reply.Size) == len(x.pixels) {
			return x.pixels, nil
		}
		x.close()
		log.Printf("[capture] MIT-SHM failed, retrying with X11 GetImage: %v", err)
	}
	raw, err := xproto.GetImage(x.conn, xproto.ImageFormatZPixmap, x.root, 0, 0, x.w, x.h, 0xffffffff).Reply()
	if err != nil || raw == nil || raw.Depth != 24 || len(raw.Data) != int(x.w)*int(x.h)*4 {
		return nil, fmt.Errorf("X11 GetImage failed: %v", err)
	}
	return raw.Data, nil
}
