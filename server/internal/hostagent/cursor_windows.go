//go:build windows

package hostagent

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"image"
	"image/png"
	"sync"
	"unsafe"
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

var (
	cursorImgMu   sync.Mutex
	lastHCursor   uintptr
	lastCursorImg CursorImage
	lastCursorOk  bool
)

func CaptureCursorImage() (CursorImage, bool) {
	ci := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	if r, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.HCursor == 0 {
		return CursorImage{}, false
	}
	cursorImgMu.Lock()
	if ci.HCursor == lastHCursor {
		img, ok := lastCursorImg, lastCursorOk
		cursorImgMu.Unlock()
		return img, ok
	}
	cursorImgMu.Unlock()

	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(ci.HCursor, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return CursorImage{}, false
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
		cursorImgMu.Lock()
		lastHCursor = ci.HCursor
		lastCursorImg = CursorImage{}
		lastCursorOk = false
		cursorImgMu.Unlock()
		return CursorImage{}, false
	}

	var bm bitmapInfoStruct
	if r, _, _ := procGetObjectW.Call(ii.HbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 {
		return CursorImage{}, false
	}
	w, h := int(bm.BmWidth), int(bm.BmHeight)
	if w <= 0 || h <= 0 || w > 128 || h > 128 {
		return CursorImage{}, false
	}

	hdc, _, _ := procCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return CursorImage{}, false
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
	if r, _, _ := procGetDIBits.Call(hdc, ii.HbmColor, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bih)), 0); r == 0 {
		return CursorImage{}, false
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
	out := CursorImage{
		HotX:  int(ii.XHotspot),
		HotY:  int(ii.YHotspot),
		W:     w,
		H:     h,
		Empty: !hasVisible && !hasAnyColor,
	}
	if hasVisible {
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, img); err != nil {
			return CursorImage{}, false
		}
		sum := sha256.Sum256(pngBuf.Bytes())
		out.PNG = base64.StdEncoding.EncodeToString(pngBuf.Bytes())
		out.Hash = hex.EncodeToString(sum[:8])
	}

	cursorImgMu.Lock()
	lastHCursor = ci.HCursor
	lastCursorImg = out
	lastCursorOk = true
	cursorImgMu.Unlock()
	return out, true
}

func CurrentCursorShape() string {
	ci := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	r1, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci)))
	if r1 == 0 || ci.HCursor == 0 {
		return "default"
	}
	load := func(id uintptr) uintptr {
		h, _, _ := procLoadCursorW.Call(0, id)
		return h
	}
	switch ci.HCursor {
	case load(32513): // IDC_IBEAM
		return "text"
	case load(32649): // IDC_HAND
		return "pointer"
	case load(32515): // IDC_CROSS
		return "crosshair"
	case load(32644): // IDC_SIZEWE
		return "ew-resize"
	case load(32645): // IDC_SIZENS
		return "ns-resize"
	case load(32642): // IDC_SIZENWSE
		return "nwse-resize"
	case load(32643): // IDC_SIZENESW
		return "nesw-resize"
	case load(32646): // IDC_SIZEALL
		return "move"
	case load(32514): // IDC_WAIT
		return "wait"
	default:
		return "default"
	}
}
