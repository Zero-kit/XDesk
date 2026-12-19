//go:build windows

package viewer

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/draw"
	"image/png"
	"unsafe"
)

var (
	procCreateDIBSection   = gdi32DLL.NewProc("CreateDIBSection")
	procCreateBitmap       = gdi32DLL.NewProc("CreateBitmap")
	procCreateIconIndirect = user32DLL.NewProc("CreateIconIndirect")
	procDestroyIcon        = user32DLL.NewProc("DestroyIcon")
)

type winIconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

// buildWinCursorFromPNG decodes a base64 PNG cursor image and creates a Win32 HCURSOR.
func buildWinCursorFromPNG(pngBase64 string, hotX, hotY int) uintptr {
	if pngBase64 == "" {
		return 0
	}
	raw, err := base64.StdEncoding.DecodeString(pngBase64)
	if err != nil || len(raw) == 0 {
		return 0
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return 0
	}
	b := decoded.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > 128 || h > 128 {
		return 0
	}
	rgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), decoded, b.Min, draw.Src)

	bih := winBitmapInfoHeader{
		BiSize:     uint32(unsafe.Sizeof(winBitmapInfoHeader{})),
		BiWidth:    int32(w),
		BiHeight:   int32(-h), // top-down
		BiPlanes:   1,
		BiBitCount: 32,
	}
	var bitsPtr uintptr
	hColor, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bih)), 0, uintptr(unsafe.Pointer(&bitsPtr)), 0, 0)
	if hColor == 0 || bitsPtr == 0 {
		return 0
	}
	defer procDeleteObject.Call(hColor)

	dst := unsafe.Slice((*byte)(unsafe.Pointer(bitsPtr)), w*h*4)
	for i := 0; i < w*h*4; i += 4 {
		a := rgba.Pix[i+3]
		// Pre-multiply RGB by alpha for Win32 layered/ARGB cursors.
		dst[i+0] = byte((uint16(rgba.Pix[i+2]) * uint16(a)) / 255) // B
		dst[i+1] = byte((uint16(rgba.Pix[i+1]) * uint16(a)) / 255) // G
		dst[i+2] = byte((uint16(rgba.Pix[i+0]) * uint16(a)) / 255) // R
		dst[i+3] = a                                                // A
	}

	hMask, _, _ := procCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, 0)
	if hMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hMask)

	if hotX < 0 {
		hotX = 0
	} else if hotX >= w {
		hotX = w - 1
	}
	if hotY < 0 {
		hotY = 0
	} else if hotY >= h {
		hotY = h - 1
	}

	ii := winIconInfo{
		FIcon:    0, // FALSE = cursor
		XHotspot: uint32(hotX),
		YHotspot: uint32(hotY),
		HbmMask:  hMask,
		HbmColor: hColor,
	}
	hCur, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hCur
}

func destroyWinCursor(hcur uintptr) {
	if hcur != 0 {
		procDestroyIcon.Call(hcur)
	}
}
