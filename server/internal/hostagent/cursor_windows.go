//go:build windows

package hostagent

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"sync"
	"time"
	"unsafe"

	hostinput "xdesk/server/internal/hostagent/input"
)

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type bitmapInfoStruct struct {
	BmType       int32
	BmWidth      int32
	BmHeight     int32
	BmWidthBytes int32
	BmPlanes     uint16
	BmBitsPixel  uint16
	BmBits       uintptr
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

const winCursorRefreshInterval = 150 * time.Millisecond

type winCursorSnapshot struct {
	handle uintptr
	at     time.Time
	image  hostinput.CursorImage
	ok     bool
}

var winCursorCache struct {
	sync.Mutex
	winCursorSnapshot
}

func (c winCursorSnapshot) fresh(handle uintptr, now time.Time) bool {
	return handle == c.handle && !c.at.IsZero() && now.Sub(c.at) < winCursorRefreshInterval
}

func captureCursorImage(handle uintptr) (hostinput.CursorImage, bool) {
	if handle == 0 {
		return hostinput.CursorImage{}, false
	}
	winCursorCache.Lock()
	defer winCursorCache.Unlock()
	now := time.Now()
	if winCursorCache.fresh(handle, now) {
		return winCursorCache.image, winCursorCache.ok
	}
	out, ok := readWinCursorImage(handle, winCursorCache.image)
	winCursorCache.winCursorSnapshot = winCursorSnapshot{handle: handle, at: now, image: out, ok: ok}
	return out, ok
}

func readWinCursorImage(handle uintptr, previous hostinput.CursorImage) (hostinput.CursorImage, bool) {
	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(handle, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return hostinput.CursorImage{}, false
	}
	defer func() {
		if ii.HbmMask != 0 {
			_, _, _ = procDeleteObject.Call(ii.HbmMask)
		}
		if ii.HbmColor != 0 {
			_, _, _ = procDeleteObject.Call(ii.HbmColor)
		}
	}()
	if ii.HbmColor == 0 {
		// Monochrome cursor (e.g. I-beam XOR mask) — fall back to shape string.
		return hostinput.CursorImage{}, false
	}

	var bm bitmapInfoStruct
	if r, _, _ := procGetObjectW.Call(ii.HbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 {
		return hostinput.CursorImage{}, false
	}
	w, h := int(bm.BmWidth), int(bm.BmHeight)
	if w <= 0 || h <= 0 || w > 128 || h > 128 {
		return hostinput.CursorImage{}, false
	}

	hdc, _, _ := procCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return hostinput.CursorImage{}, false
	}
	defer func() { _, _, _ = procDeleteDC.Call(hdc) }()

	bih := bitmapInfoHeader{
		BiSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:    int32(w),
		BiHeight:   int32(-h), // top-down DIB
		BiPlanes:   1,
		BiBitCount: 32,
	}
	buf := make([]byte, w*h*4)
	if r, _, _ := procGetDIBits.Call(hdc, ii.HbmColor, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bih)), 0); r != uintptr(h) {
		return hostinput.CursorImage{}, false
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	hasVisible := false
	hasAnyColor := false
	for i := 0; i < len(buf); i += 4 {
		b, g, r, a := buf[i], buf[i+1], buf[i+2], buf[i+3]
		if a > 0 {
			hasVisible = true
		}
		if r > 0 || g > 0 || b > 0 {
			hasAnyColor = true
		}
		img.Pix[i] = r
		img.Pix[i+1] = g
		img.Pix[i+2] = b
		img.Pix[i+3] = a
	}

	// Only treat a cursor as transparent when both alpha and RGB are completely zero;
	// legacy masked cursors store RGB with alpha=0 and must not trigger 3D lock.
	out := hostinput.CursorImage{
		HotX:  int(ii.XHotspot),
		HotY:  int(ii.YHotspot),
		W:     w,
		H:     h,
		Empty: !hasVisible && !hasAnyColor,
	}
	if hasVisible {
		out.Hash = hostinput.CursorImageHash(img.Pix, out.HotX, out.HotY, w, h)
		if out.Hash == previous.Hash {
			return previous, true
		}
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, img); err != nil {
			return hostinput.CursorImage{}, false
		}
		out.PNG = base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	}

	return out, true
}

var systemCursorShapes = sync.OnceValue(func() map[uintptr]string {
	shapes := make(map[uintptr]string)
	for id, name := range map[uintptr]string{
		32513: "text", 32649: "pointer", 32515: "crosshair",
		32644: "ew-resize", 32645: "ns-resize", 32642: "nwse-resize",
		32643: "nesw-resize", 32646: "move", 32514: "wait",
	} {
		if h, _, _ := procLoadCursorW.Call(0, id); h != 0 {
			shapes[h] = name
		}
	}
	return shapes
})

func cursorShape(handle uintptr) string {
	if shape := systemCursorShapes()[handle]; shape != "" {
		return shape
	}
	return "default"
}
