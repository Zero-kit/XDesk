//go:build windows

package viewer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/windows"
	"time"
	"unsafe"
)

const cfDIB = 8

var (
	procGlobalFree = kernel32DLL.NewProc("GlobalFree")
	procGetDC      = user32DLL.NewProc("GetDC")
	procReleaseDC  = user32DLL.NewProc("ReleaseDC")
	procGetDIBitsW = gdi32DLL.NewProc("GetDIBits")
	procGlobalSize = kernel32DLL.NewProc("GlobalSize")
)

type winBitmapInfoHeader struct {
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

// writeWinClipboardNRGBA writes an NRGBA image as a bottom-up 32-bit CF_DIB to the Windows clipboard.
func writeWinClipboardNRGBA(img *image.NRGBA) bool {
	if img == nil {
		return false
	}
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return false
	}
	hdrSize := int(unsafe.Sizeof(winBitmapInfoHeader{}))
	pixSize := w * h * 4
	total := hdrSize + pixSize

	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(total))
	if hMem == 0 {
		return false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return false
	}
	bih := (*winBitmapInfoHeader)(unsafe.Pointer(ptr))
	*bih = winBitmapInfoHeader{
		BiSize:      uint32(hdrSize),
		BiWidth:     int32(w),
		BiHeight:    int32(h), // bottom-up DIB for maximum Windows app compatibility
		BiPlanes:    1,
		BiBitCount:  32,
		BiSizeImage: uint32(pixSize),
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr+uintptr(hdrSize))), pixSize)
	for y := 0; y < h; y++ {
		srcY := h - 1 - y
		for x := 0; x < w; x++ {
			so := img.PixOffset(img.Bounds().Min.X+x, img.Bounds().Min.Y+srcY)
			do := (y*w + x) * 4
			dst[do+0] = img.Pix[so+2] // B
			dst[do+1] = img.Pix[so+1] // G
			dst[do+2] = img.Pix[so+0] // R
			dst[do+3] = img.Pix[so+3] // A
		}
	}
	procGlobalUnlock.Call(hMem)

	return publishWinClipboard(cfDIB, hMem)
}

// The clipboard requires a real window owner. The allocation transfers to
// Windows only on success; keep each open/read-or-write/close on one thread.
func publishWinClipboard(format, hMem uintptr) (published bool) {
	defer func() {
		if !published {
			procGlobalFree.Call(hMem)
		}
	}()
	winUI.mu.Lock()
	owner := winUI.hwnd
	winUI.mu.Unlock()
	if owner == 0 {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := procOpenClipboard.Call(owner); ok == 0 {
		return false
	}
	defer procCloseClipboard.Call()
	if ok, _, _ := procEmptyClipboard.Call(); ok == 0 {
		return false
	}
	ok, _, _ := procSetClipboardData.Call(format, hMem)
	return ok != 0
}

// writeWinClipboardPNG decodes PNG bytes and writes them to the Windows clipboard as CF_DIB.
func writeWinClipboardPNG(pngBytes []byte) {
	if len(pngBytes) == 0 {
		return
	}
	decoded, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return
	}
	b := decoded.Bounds()
	nrgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(nrgba, nrgba.Bounds(), decoded, b.Min, draw.Src)
	writeWinClipboardNRGBA(nrgba)
}

// readWinClipboardPNG reads a CF_DIB (24-bit or 32-bit uncompressed) image from the Windows clipboard as PNG.
func readWinClipboardPNG() []byte {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := procOpenClipboard.Call(0); ok == 0 {
		return nil
	}
	defer procCloseClipboard.Call()

	hMem, _, _ := procGetClipboardData.Call(cfDIB)
	if hMem == 0 {
		return nil
	}
	sz, _, _ := procGlobalSize.Call(hMem)
	if sz < 40 || sz > 32<<20 {
		return nil
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return nil
	}
	defer procGlobalUnlock.Call(hMem)

	raw := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), sz)
	hdrSize := int(binary.LittleEndian.Uint32(raw[0:4]))
	w := int(int32(binary.LittleEndian.Uint32(raw[4:8])))
	rawH := int(int32(binary.LittleEndian.Uint32(raw[8:12])))
	bpp := int(binary.LittleEndian.Uint16(raw[14:16]))
	comp := binary.LittleEndian.Uint32(raw[16:20])

	topDown := rawH < 0
	h := rawH
	if topDown {
		h = -rawH
	}
	if w <= 0 || h <= 0 || w > 4096 || h > 4096 || (bpp != 24 && bpp != 32) || (comp != 0 && comp != 3) {
		return nil
	}
	pixOff := hdrSize
	if comp == 3 && hdrSize == 40 {
		pixOff += 12 // BI_BITFIELDS masks
	}
	stride := ((w*bpp + 31) / 32) * 4
	if pixOff+stride*h > len(raw) {
		return nil
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcRow := y
		if !topDown {
			srcRow = h - 1 - y
		}
		rowOff := pixOff + srcRow*stride
		for x := 0; x < w; x++ {
			so := rowOff + x*(bpp/8)
			do := (y*w + x) * 4
			img.Pix[do+0] = raw[so+2] // R
			img.Pix[do+1] = raw[so+1] // G
			img.Pix[do+2] = raw[so+0] // B
			img.Pix[do+3] = 255
		}
	}

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil || out.Len() > viewerClipImgMaxBytes {
		return nil
	}
	return out.Bytes()
}

// captureWinScreenshot captures the current video child window to ~/Desktop/XDesk_<timestamp>.png
// and copies the screenshot to the Windows clipboard.
func captureWinScreenshot(targetHwnd uintptr) (string, error) {
	if targetHwnd == 0 {
		return "", errors.New(Localized("窗口未就绪", "Window not ready"))
	}
	var rc winRect
	procGetClientRect.Call(targetHwnd, uintptr(unsafe.Pointer(&rc)))
	w := int(rc.Right - rc.Left)
	h := int(rc.Bottom - rc.Top)
	if w <= 0 || h <= 0 {
		return "", errors.New(Localized("画面尺寸无效", "Invalid frame size"))
	}

	hdcSrc, _, _ := procGetDC.Call(targetHwnd)
	if hdcSrc == 0 {
		return "", errors.New(Localized("获取窗口 DC 失败", "Could not get window DC"))
	}
	defer procReleaseDC.Call(targetHwnd, hdcSrc)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcSrc)
	if hdcMem == 0 {
		return "", errors.New(Localized("创建内存 DC 失败", "Could not create memory DC"))
	}
	defer procDeleteDC.Call(hdcMem)

	hBmp, _, _ := procCreateCompatibleBitmap.Call(hdcSrc, uintptr(w), uintptr(h))
	if hBmp == 0 {
		return "", errors.New(Localized("创建位图失败", "Could not create bitmap"))
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBmp)
	ok, _, _ := procBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h), hdcSrc, 0, 0, 0x00CC0020) // SRCCOPY
	procSelectObject.Call(hdcMem, oldObj)
	if ok == 0 {
		return "", errors.New(Localized("获取视频画面失败", "Could not capture the video"))
	}

	bih := winBitmapInfoHeader{
		BiSize:     uint32(unsafe.Sizeof(winBitmapInfoHeader{})),
		BiWidth:    int32(w),
		BiHeight:   int32(-h), // top-down
		BiPlanes:   1,
		BiBitCount: 32,
	}
	buf := make([]byte, w*h*4)
	r, _, _ := procGetDIBitsW.Call(hdcMem, hBmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bih)), 0)
	if r == 0 {
		return "", errors.New(Localized("读取像素失败", "Could not read pixels"))
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 {
		img.Pix[i] = buf[i+2]
		img.Pix[i+1] = buf[i+1]
		img.Pix[i+2] = buf[i]
		img.Pix[i+3] = 255
	}

	desktop, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return "", err
	}
	fileName := fmt.Sprintf("XDesk_%s.png", time.Now().Format("20060102_150405.000"))
	dest := filepath.Join(desktop, fileName)
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	err = png.Encode(f, img)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(dest)
		return "", err
	}
	if !writeWinClipboardNRGBA(img) {
		return fileName, errors.New("clipboard unavailable")
	}
	return fileName, nil
}
