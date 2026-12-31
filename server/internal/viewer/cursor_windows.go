//go:build windows

package viewer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"unsafe"

	lru "github.com/hashicorp/golang-lru/v2"
	cursorimg "xdesk/server/internal/viewer/cursor"
)

var (
	procCreateDIBSection   = gdi32DLL.NewProc("CreateDIBSection")
	procCreateBitmap       = gdi32DLL.NewProc("CreateBitmap")
	procCreateIconIndirect = user32DLL.NewProc("CreateIconIndirect")
	procDestroyIcon        = user32DLL.NewProc("DestroyIcon")

	winCursorCache, _ = lru.NewWithEvict[string, uintptr](maxWinCursorHandles, func(_ string, handle uintptr) {
		procDestroyIcon.Call(handle)
	})
)

const maxWinCursorHandles = 32

type winIconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

// buildWinCursorFromPNG decodes a base64 PNG cursor image and returns a cached
// Win32 HCURSOR (bounded LRU to avoid GDI handle churn and leaks).
func buildWinCursorFromPNG(pngBase64 string, hotX, hotY int) uintptr {
	if pngBase64 == "" {
		return 0
	}
	sum := sha256.Sum256([]byte(pngBase64))
	key := fmt.Sprintf("%s:%d:%d", hex.EncodeToString(sum[:8]), hotX, hotY)

	if h, ok := winCursorCache.Get(key); ok {
		return h
	}

	rgba := cursorimg.DecodeBitmap(pngBase64)
	if rgba == nil {
		return 0
	}
	w, h := rgba.Rect.Dx(), rgba.Rect.Dy()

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
		dst[i+3] = a                                               // A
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
	if hCur == 0 {
		return 0
	}

	// Another decoder may have installed the same cursor while we built it.
	if existing, found, _ := winCursorCache.PeekOrAdd(key, hCur); found {
		procDestroyIcon.Call(hCur)
		return existing
	}
	return hCur
}

func clearWinCursorCache() {
	winCursorCache.Purge()
}
