//go:build windows

package viewer

import (
	"errors"
	"image"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/screenshot"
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
	return winclipboard.PNGFromDIB(raw, stream.MaxClipboardImage)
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
	backBuffer, err := r.swapChain.GetObject("GetBuffer(screenshot)", 9, uint32(0), unsafe.Pointer(&iidID3D11Texture2))
	if err != nil {
		return winScreenshot{err: err}
	}
	defer backBuffer.Release()
	var desc d3d11Texture2DDesc
	backBuffer.Call(10, unsafe.Pointer(&desc))
	if desc.Width == 0 || desc.Height == 0 || desc.Width > 8192 || desc.Height > 8192 ||
		(desc.Format != 87 && desc.Format != 24) {
		return winScreenshot{err: errors.New(Localized("画面格式无效", "Invalid screenshot frame format"))}
	}
	desc.Usage, desc.CPUAccessFlags = 3, 0x20000 // STAGING, CPU read
	desc.BindFlags, desc.MiscFlags = 0, 0
	staging, err := r.dev.GetObject("CreateTexture2D(screenshot)", 5, unsafe.Pointer(&desc), 0)
	if err != nil {
		return winScreenshot{err: err}
	}
	defer staging.Release()
	r.dc.Call(33, 0, 0, 0) // Unbind the render target before copying it.
	r.dc.Call(47, staging, backBuffer)
	var mapped struct {
		data                 unsafe.Pointer
		rowPitch, depthPitch uint32
	}
	if err := r.dc.Invoke("Map(screenshot)", 14, staging, 0, 1, 0, unsafe.Pointer(&mapped)); err != nil {
		r.checkDeviceRemoved()
		return winScreenshot{err: err}
	}
	defer r.dc.Call(15, staging, 0)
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

	img := screenshot.SDRImage(shot.pixels, shot.width, shot.height, shot.hdr)
	if img == nil {
		return "", errors.New(Localized("画面格式无效", "Invalid screenshot frame format"))
	}

	desktop, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return "", err
	}
	fileName, err := screenshot.SavePNG(desktop, img, nil)
	if err != nil {
		return "", err
	}
	if !writeWinClipboardNRGBA(img) {
		return fileName, errors.New("clipboard unavailable")
	}
	return fileName, nil
}
