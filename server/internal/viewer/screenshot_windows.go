//go:build windows

package viewer

import (
	"encoding/binary"
	"errors"
	"image"
	"math"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/winclipboard"
)

const cfDIB = 8

var (
	procGlobalFree = kernel32DLL.NewProc("GlobalFree")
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
	return writeWinClipboardDIB(winclipboard.PackDIB(img))
}

func writeWinClipboardDIB(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(raw)))
	if hMem == 0 {
		return false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return false
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(raw)), raw)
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
	writeWinClipboardDIB(winclipboard.DIBFromPNG(pngBytes))
}

func readWinClipboardPNG() []byte {
	var raw []byte
	func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if ok, _, _ := procOpenClipboard.Call(0); ok == 0 {
			return
		}
		defer procCloseClipboard.Call()
		hMem, _, _ := procGetClipboardData.Call(cfDIB)
		if hMem == 0 {
			return
		}
		sz, _, _ := procGlobalSize.Call(hMem)
		if sz < 40 || sz > winclipboard.MaxDIBBytes {
			return
		}
		ptr, _, _ := procGlobalLock.Call(hMem)
		if ptr == 0 {
			return
		}
		defer procGlobalUnlock.Call(hMem)
		raw = append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(ptr)), sz)...)
	}()
	return winclipboard.PNGFromDIB(raw, viewerClipImgMaxBytes)
}

type winScreenshot struct {
	width, height int
	hdr           bool
	pixels        []byte
	err           error
}

// Runs only on the renderer thread. Re-draw before copying the flip-model
// backbuffer, whose contents are undefined after Present(FLIP_DISCARD).
func (r *winRenderer) snapshotBackBuffer() winScreenshot {
	if r.presentedCount == 0 || !r.drawCurrentVideo() {
		return winScreenshot{err: errors.New(Localized("暂无可截取的视频画面", "No frame to capture"))}
	}
	backBuffer, err := r.swapChain.object("GetBuffer(screenshot)", 9, uint32(0), unsafe.Pointer(&iidID3D11Texture2))
	if err != nil {
		return winScreenshot{err: err}
	}
	defer backBuffer.release()
	var desc d3d11Texture2DDesc
	backBuffer.call(10, unsafe.Pointer(&desc))
	if desc.Width == 0 || desc.Height == 0 || desc.Width > 8192 || desc.Height > 8192 ||
		(desc.Format != 87 && desc.Format != 24) {
		return winScreenshot{err: errors.New(Localized("画面格式无效", "Invalid screenshot frame format"))}
	}
	desc.Usage, desc.CPUAccessFlags = 3, 0x20000 // STAGING, CPU read
	desc.BindFlags, desc.MiscFlags = 0, 0
	staging, err := r.dev.object("CreateTexture2D(screenshot)", 5, unsafe.Pointer(&desc), 0)
	if err != nil {
		return winScreenshot{err: err}
	}
	defer staging.release()
	r.dc.call(33, 0, 0, 0) // Unbind the render target before copying it.
	r.dc.call(47, staging, backBuffer)
	var mapped struct {
		data                 unsafe.Pointer
		rowPitch, depthPitch uint32
	}
	if err := r.dc.invoke("Map(screenshot)", 14, staging, 0, 1, 0, unsafe.Pointer(&mapped)); err != nil {
		r.checkDeviceRemoved()
		return winScreenshot{err: err}
	}
	defer r.dc.call(15, staging, 0)
	rowBytes := int(desc.Width) * 4
	if mapped.data == nil || mapped.rowPitch < uint32(rowBytes) {
		return winScreenshot{err: errors.New(Localized("读取像素失败", "Could not read pixels"))}
	}
	pixels := make([]byte, rowBytes*int(desc.Height))
	for y := range int(desc.Height) {
		row := unsafe.Slice((*byte)(unsafe.Add(mapped.data, y*int(mapped.rowPitch))), rowBytes)
		copy(pixels[y*rowBytes:], row)
	}
	return winScreenshot{width: int(desc.Width), height: int(desc.Height), hdr: desc.Format == 24, pixels: pixels}
}

func captureWinScreenshot(r *winRenderer) (string, error) {
	if r == nil {
		return "", errors.New(Localized("窗口未就绪", "Window not ready"))
	}
	request := make(chan winScreenshot, 1)
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	select {
	case r.screenshots <- request:
	case <-r.doneCh:
		return "", errors.New(Localized("窗口未就绪", "Window not ready"))
	case <-timeout.C:
		return "", errors.New(Localized("截取画面超时", "Screenshot timed out"))
	}
	var shot winScreenshot
	select {
	case shot = <-request:
		if shot.err != nil {
			return "", shot.err
		}
	case <-r.doneCh:
		return "", errors.New(Localized("窗口未就绪", "Window not ready"))
	case <-timeout.C:
		return "", errors.New(Localized("截取画面超时", "Screenshot timed out"))
	}

	img := shot.sdrImage()

	desktop, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return "", err
	}
	fileName, err := saveScreenshotPNG(desktop, img, nil)
	if err != nil {
		return "", err
	}
	if !writeWinClipboardNRGBA(img) {
		return fileName, errors.New("clipboard unavailable")
	}
	return fileName, nil
}

// Convert HDR10 PQ/BT.2020 into a displayable SDR screenshot. This conversion
// and PNG encoding run outside the render loop.
func (shot winScreenshot) sdrImage() *image.NRGBA {
	img := &image.NRGBA{Pix: shot.pixels, Stride: shot.width * 4, Rect: image.Rect(0, 0, shot.width, shot.height)}
	if !shot.hdr {
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+2] = img.Pix[i+2], img.Pix[i]
			img.Pix[i+3] = 255
		}
		return img
	}
	var pq [1024]float64
	for i := range pq {
		const m1, m2 = 2610.0 / 16384, 2523.0 / 32
		const c1, c2, c3 = 3424.0 / 4096, 2413.0 / 128, 2392.0 / 128
		p := math.Pow(float64(i)/1023, 1/m2)
		pq[i] = math.Pow(max(0, (p-c1)/(c2-c3*p)), 1/m1) * (10000.0 / 203)
	}
	for i := 0; i < len(img.Pix); i += 4 {
		pixel := binary.LittleEndian.Uint32(img.Pix[i:])
		r, g, b := pq[pixel&1023], pq[pixel>>10&1023], pq[pixel>>20&1023]
		red := max(0, 1.6605*r-0.5876*g-0.0728*b)
		green := max(0, -0.1246*r+1.1329*g-0.0083*b)
		blue := max(0, -0.0182*r-0.1006*g+1.1187*b)
		peak := max(red, green, blue)
		if peak > 0.75 {
			scale := (1 - 0.0625/(peak-0.5)) / peak // Smooth highlight roll-off above SDR white.
			red, green, blue = red*scale, green*scale, blue*scale
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = screenshotSRGB(red), screenshotSRGB(green), screenshotSRGB(blue), 255
	}
	return img
}

func screenshotSRGB(v float64) byte {
	if v > 0.0031308 {
		v = 1.055*math.Pow(v, 1.0/2.4) - 0.055
	} else {
		v *= 12.92
	}
	return byte(math.Round(min(1, max(0, v)) * 255))
}
