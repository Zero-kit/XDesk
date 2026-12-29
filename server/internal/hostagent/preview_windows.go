//go:build windows

package hostagent

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"syscall"
	"unsafe"

	"xdesk/server/internal/hostagent/winservice"
)

var (
	previewUser32        = syscall.NewLazyDLL("user32.dll")
	previewGdi32         = syscall.NewLazyDLL("gdi32.dll")
	procPrevGetDC        = previewUser32.NewProc("GetDC")
	procPrevReleaseDC    = previewUser32.NewProc("ReleaseDC")
	procPrevGetSysMetric = previewUser32.NewProc("GetSystemMetrics")
	procPrevCreateCompDC = previewGdi32.NewProc("CreateCompatibleDC")
	procPrevDeleteDC     = previewGdi32.NewProc("DeleteDC")
	procPrevCreateBmp    = previewGdi32.NewProc("CreateCompatibleBitmap")
	procPrevSelectObj    = previewGdi32.NewProc("SelectObject")
	procPrevDeleteObj    = previewGdi32.NewProc("DeleteObject")
	procPrevBitBlt       = previewGdi32.NewProc("BitBlt")
	procPrevGetDIBits    = previewGdi32.NewProc("GetDIBits")
)

type previewBitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// CapturePreviewJPEG captures the primary screen via GDI BitBlt so it never contends
// with active DXGI Desktop Duplication streaming sessions.
func CapturePreviewJPEG(maxWidth int) ([]byte, error) {
	if maxWidth <= 0 {
		maxWidth = 480
	}
	var raw []byte
	var w, h int
	var err error
	winservice.RunOnInputDesktop(func(desktopErr error) {
		if desktopErr != nil {
			err = desktopErr
			return
		}
		raw, w, h, err = capturePreviewDIB()
	})
	if err != nil {
		return nil, err
	}
	dw, dh := w, h
	if dw > maxWidth {
		dw = maxWidth
		dh = max(1, (h*dw)/w)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := (y * h) / dh
		srcRow := sy * w * 4
		dstRow := y * dst.Stride
		for x := 0; x < dw; x++ {
			sx := (x * w) / dw
			soff := srcRow + sx*4
			doff := dstRow + x*4
			dst.Pix[doff] = raw[soff+2]   // R
			dst.Pix[doff+1] = raw[soff+1] // G
			dst.Pix[doff+2] = raw[soff]   // B
			dst.Pix[doff+3] = 255
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 65}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func capturePreviewDIB() ([]byte, int, int, error) {
	sw, _, _ := procPrevGetSysMetric.Call(0)
	sh, _, _ := procPrevGetSysMetric.Call(1)
	w, h := int(sw), int(sh)
	if w <= 0 || h <= 0 {
		return nil, 0, 0, fmt.Errorf("invalid screen size")
	}

	hdcScreen, _, _ := procPrevGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, 0, 0, fmt.Errorf("GetDC failed")
	}
	defer procPrevReleaseDC.Call(0, hdcScreen)

	hBmp, _, _ := procPrevCreateBmp.Call(hdcScreen, uintptr(w), uintptr(h))
	if hBmp == 0 {
		return nil, 0, 0, fmt.Errorf("CreateCompatibleBitmap failed")
	}
	defer procPrevDeleteObj.Call(hBmp)

	hdcMem, _, _ := procPrevCreateCompDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, 0, 0, fmt.Errorf("CreateCompatibleDC failed")
	}
	// Destroy the DC first if restoring the selected object fails.
	defer procPrevDeleteDC.Call(hdcMem)
	oldObj, _, _ := procPrevSelectObj.Call(hdcMem, hBmp)
	if oldObj == 0 {
		return nil, 0, 0, fmt.Errorf("SelectObject failed")
	}

	const srcCopy = 0x00CC0020
	r1, _, _ := procPrevBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h), hdcScreen, 0, 0, srcCopy)
	// GetDIBits requires hBmp to be deselected from every DC.
	if restored, _, _ := procPrevSelectObj.Call(hdcMem, oldObj); restored == 0 {
		return nil, 0, 0, fmt.Errorf("restore selected bitmap failed")
	}
	if r1 == 0 {
		return nil, 0, 0, fmt.Errorf("BitBlt failed")
	}

	raw := make([]byte, w*h*4)
	bih := previewBitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(previewBitmapInfoHeader{})),
		Width:       int32(w),
		Height:      -int32(h), // top-down DIB
		Planes:      1,
		BitCount:    32,
		Compression: 0, // BI_RGB
	}
	lines, _, _ := procPrevGetDIBits.Call(
		hdcScreen,
		hBmp,
		0,
		uintptr(h),
		uintptr(unsafe.Pointer(&raw[0])),
		uintptr(unsafe.Pointer(&bih)),
		0, // DIB_RGB_COLORS
	)
	if lines != uintptr(h) {
		return nil, 0, 0, fmt.Errorf("GetDIBits read %d of %d lines", lines, h)
	}
	return raw, w, h, nil
}
