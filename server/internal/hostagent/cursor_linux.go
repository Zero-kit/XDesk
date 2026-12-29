//go:build linux

package hostagent

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"log"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	hostinput "xdesk/server/internal/hostagent/input"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// All peers observe the same X server. Keep the connection and expensive
// image work shared, but leave warp detection and debounce per session.
var xMouse struct {
	sync.Mutex
	users int
	retry time.Time
	*xPointer
}

type xPointer struct {
	conn         *xgb.Conn
	root         xproto.Window
	bounds       image.Rectangle
	xtest, dirty bool
	img          hostinput.CursorImage
	child        xproto.Window
	target       image.Rectangle
	targetAt     time.Time
	keys         map[xproto.Keysym]byte
	pressed      [256]byte
}

func (x *xPointer) close() {
	// XGB Close drains the queued writes and waits for an X11 round trip.
	// Closing the underlying socket directly could lose the last key-up.
	x.conn.Close()
	// XGB registers extension events globally. Wait for this reader to
	// finish before initializing extensions on a replacement connection.
	for {
		if ev, err := x.conn.WaitForEvent(); ev == nil && err == nil {
			return
		}
	}
}

// Caller holds xMouse. Do not spawn a tool (or reconnect) per movement.
func openXPointer() *xPointer {
	if xMouse.xPointer != nil {
		return xMouse.xPointer
	}
	if os.Getenv("DISPLAY") == "" || time.Now().Before(xMouse.retry) {
		return nil
	}
	xMouse.retry = time.Now().Add(2 * time.Second)
	c, err := xgb.NewConn()
	if err != nil {
		log.Printf("[input] X11 connection unavailable: %v", err)
		return nil
	}
	setup := xproto.Setup(c)
	if c.DefaultScreen < 0 || c.DefaultScreen >= len(setup.Roots) {
		c.Close()
		return nil
	}
	screen := setup.DefaultScreen(c)
	x := &xPointer{
		conn:   c,
		root:   screen.Root,
		bounds: image.Rect(0, 0, int(screen.WidthInPixels), int(screen.HeightInPixels)),
		xtest:  xtest.Init(c) == nil,
	}
	xproto.ChangeWindowAttributes(c, x.root, xproto.CwEventMask, []uint32{xproto.EventMaskStructureNotify})
	if xfixes.Init(c) == nil {
		if version, err := xfixes.QueryVersion(c, 2, 0).Reply(); err == nil && version.MajorVersion >= 1 {
			x.dirty = xfixes.SelectCursorInputChecked(c, x.root, xfixes.CursorNotifyMaskDisplayCursor).Check() == nil
		}
	}
	if !x.dirty {
		log.Print("[input] XFixes unavailable, cursor detection limited to center warps")
	}
	if !x.xtest {
		log.Print("[input] XTest unavailable, mouse input disabled")
	}
	xMouse.retry = time.Time{}
	xMouse.xPointer = x
	return x
}

type cursorSampler struct{ attached bool }

func (s *cursorSampler) close() {
	xMouse.Lock()
	defer xMouse.Unlock()
	if s.attached {
		s.attached = false
		xMouse.users--
		if xMouse.users == 0 && xMouse.xPointer != nil {
			xMouse.close()
			xMouse.xPointer = nil
		}
	}
}

func (s *cursorSampler) read(_ uint32, pipeline string) (hostinput.Observation, bool) {
	xMouse.Lock()
	defer xMouse.Unlock()
	if !s.attached {
		s.attached = true
		xMouse.users++
	}
	// A native Wayland portal can be sharing an arbitrary surface. Its
	// coordinates and cursor are unrelated to the XWayland root.
	free := hostinput.Observation{CursorSample: hostinput.CursorSample{CursorShowing: true}}
	if !strings.Contains(pipeline, "x11grab") {
		return free, true
	}
	x := openXPointer()
	if x == nil {
		return free, true
	}
	pos, err := xproto.QueryPointer(x.conn, x.root).Reply()
	if err != nil {
		x.close()
		xMouse.xPointer = nil
		xMouse.retry = time.Now().Add(2 * time.Second)
		return free, true
	}
	if !pos.SameScreen {
		return free, true
	}
	for {
		ev, err := x.conn.PollForEvent()
		if ev == nil && err == nil {
			break
		}
		switch e := ev.(type) {
		case xfixes.CursorNotifyEvent:
			x.dirty = true
		case xproto.MappingNotifyEvent:
			x.keys = nil
		case xproto.ConfigureNotifyEvent:
			if e.Window == x.root {
				x.bounds = image.Rect(0, 0, int(e.Width), int(e.Height))
				x.targetAt = time.Time{}
			}
		}
	}
	// QueryPointer is a small round trip. Request the ARGB bitmap only
	// when the X server has notified us of a cursor change.
	if x.dirty {
		if reply, err := xfixes.GetCursorImage(x.conn).Reply(); err == nil {
			x.img = xCursorImage(reply)
			x.dirty = false
		}
	}
	// x11grab captures the whole root, even when the primary output starts
	// at an offset. Windowed games warp to the center of their own window.
	if pos.Child != x.child || time.Since(x.targetAt) > 500*time.Millisecond {
		x.child, x.targetAt, x.target = pos.Child, time.Now(), x.bounds
		if x.child != 0 {
			if g, err := xproto.GetGeometry(x.conn, xproto.Drawable(x.child)).Reply(); err == nil {
				left, top := int(g.X)+int(g.BorderWidth), int(g.Y)+int(g.BorderWidth)
				x.target = image.Rect(left, top, left+int(g.Width), top+int(g.Height))
			}
		}
	}
	return hostinput.Observation{
		CursorSample: hostinput.CursorSample{CursorShowing: !x.img.Empty, X: int(pos.RootX), Y: int(pos.RootY)},
		Bounds:       x.bounds, WarpTarget: x.target, Shape: "default", Image: x.img,
	}, true
}

func xCursorImage(reply *xfixes.GetCursorImageReply) hostinput.CursorImage {
	w, h := int(reply.Width), int(reply.Height)
	if w == 0 || h == 0 || len(reply.CursorImage) != w*h {
		return hostinput.CursorImage{}
	}
	out := hostinput.CursorImage{W: w, H: h, HotX: int(reply.Xhot), HotY: int(reply.Yhot), Empty: true}
	for _, pixel := range reply.CursorImage {
		if pixel>>24 != 0 {
			out.Empty = false
			break
		}
	}
	if out.Empty || w > 128 || h > 128 {
		return out
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, p := range reply.CursorImage {
		rgba.Pix[4*i], rgba.Pix[4*i+1], rgba.Pix[4*i+2], rgba.Pix[4*i+3] = byte(p>>16), byte(p>>8), byte(p), byte(p>>24)
	}
	var buf bytes.Buffer
	if png.Encode(&buf, rgba) == nil {
		out.Hash = hostinput.CursorImageHash(buf.Bytes(), out.HotX, out.HotY, w, h)
		out.PNG = base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	return out
}

func withXMouse(send func(*xPointer)) {
	xMouse.Lock()
	defer xMouse.Unlock()
	x := openXPointer()
	if x == nil {
		return
	}
	if x.xtest {
		send(x)
	}
	// A button release can race the last sampler shutting down.
	if xMouse.users == 0 {
		x.close()
		xMouse.xPointer = nil
	}
}

func InjectMouseRelative(dx, dy int) {
	withXMouse(func(x *xPointer) {
		xtest.FakeInput(x.conn, xproto.MotionNotify, 1, 0, 0, int16(dx), int16(dy), 0)
	})
}

func injectMouseOnDisplay(_ uint32, nx, ny float64) {
	withXMouse(func(x *xPointer) {
		axis := func(v float64, size int) int16 {
			return int16(math.Round(min(1.0, max(0.0, v)) * float64(size-1)))
		}
		xtest.FakeInput(x.conn, xproto.MotionNotify, 0, 0, x.root, axis(nx, x.bounds.Dx()), axis(ny, x.bounds.Dy()), 0)
	})
}

func (x *xPointer) button(button byte, down bool) {
	event := byte(xproto.ButtonRelease)
	if down {
		event = xproto.ButtonPress
	}
	xtest.FakeInput(x.conn, event, button, 0, 0, 0, 0, 0)
}

func InjectMouseButton(button int, down bool) {
	buttons := [...]byte{1, 2, 3, 8, 9}
	if button >= 0 && button < len(buttons) {
		withXMouse(func(x *xPointer) { x.button(buttons[button], down) })
	}
}

func InjectMouseWheelXY(dx, dy int) {
	withXMouse(func(x *xPointer) {
		tap := func(button byte) {
			x.button(button, true)
			x.button(button, false)
		}
		for range dy / 120 {
			tap(4)
		}
		for range -dy / 120 {
			tap(5)
		}
		for range -dx / 120 {
			tap(6)
		}
		for range dx / 120 {
			tap(7)
		}
	})
}

// Query the server's layout once per mapping change. Prefer unshifted
// columns and remember pressed keycodes across live layout changes.
func (x *xPointer) loadKeys() {
	setup := xproto.Setup(x.conn)
	count := byte(setup.MaxKeycode - setup.MinKeycode + 1)
	m, err := xproto.GetKeyboardMapping(x.conn, setup.MinKeycode, count).Reply()
	if err != nil || m.KeysymsPerKeycode == 0 {
		return
	}
	x.keys = make(map[xproto.Keysym]byte)
	cols := int(m.KeysymsPerKeycode)
	for col := 0; col < cols; col++ {
		for i := col; i < len(m.Keysyms); i += cols {
			sym := m.Keysyms[i]
			if sym != 0 && x.keys[sym] == 0 {
				x.keys[sym] = byte(setup.MinKeycode) + byte(i/cols)
			}
		}
	}
}

func InjectKey(vk uint16, down bool) {
	if int(vk) >= len(xPointer{}.pressed) {
		return
	}
	sym := hostinput.LinuxKeysym(vk)
	if sym == 0 {
		return
	}
	withXMouse(func(x *xPointer) {
		if x.keys == nil {
			x.loadKeys()
		}
		code := x.pressed[vk]
		if code == 0 {
			code = x.keys[xproto.Keysym(sym)]
		}
		if code == 0 {
			return
		}
		event := byte(xproto.KeyRelease)
		if down {
			event = xproto.KeyPress
			x.pressed[vk] = code
		} else {
			x.pressed[vk] = 0
		}
		xtest.FakeInput(x.conn, event, code, 0, 0, 0, 0, 0)
	})
}
