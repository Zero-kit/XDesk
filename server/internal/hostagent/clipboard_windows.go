//go:build windows

package hostagent

import (
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"xdesk/server/internal/winclipboard"
)

const (
	cfUnicodeText = 13
	cfDIB         = 8
	gmemMoveable  = 0x0002
)

// runIsolatedClipboardThread runs fn on a dedicated OS thread that exits without
// UnlockOSThread so the thread (which creates a hidden STATIC HWND) is never reused
// by goroutines calling SetThreadDesktop(Winlogon).
func runIsolatedClipboardThread(fn func()) {
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)
		fn()
	}()
	<-done
}

func WriteClipboardText(text string) bool {
	okOut := false
	u16, err := syscall.UTF16FromString(text)
	if err != nil || len(u16) == 0 {
		return false
	}
	runIsolatedClipboardThread(func() {
		// EmptyClipboard needs a real owner for the following SetClipboardData.
		class, _ := syscall.UTF16PtrFromString("STATIC")
		const hwndMessage = ^uintptr(2)
		hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, 0, 0)
		if hwnd == 0 {
			return
		}
		defer procDestroyWindow.Call(hwnd)
		if r, _, _ := procOpenClipboard.Call(hwnd); r == 0 {
			return
		}
		defer procCloseClipboard.Call()

		byteLen := uintptr(len(u16) * 2)
		hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, byteLen)
		if hMem == 0 {
			return
		}
		ptr, _, _ := procGlobalLock.Call(hMem)
		if ptr == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
		copy(dst, u16)
		procGlobalUnlock.Call(hMem)

		if ok, _, _ := procEmptyClipboard.Call(); ok == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		// Ownership transfers to the system on success; free only on failure.
		if r, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem); r == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		okOut = true
	})
	return okOut
}

var getClipboardSequence = user32.NewProc("GetClipboardSequenceNumber")

func clipboardRevision() uint64 {
	n, _, _ := getClipboardSequence.Call()
	return uint64(n)
}

func ReadClipboardText() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := procOpenClipboard.Call(0); r == 0 {
		return ""
	}
	defer procCloseClipboard.Call()

	hMem, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if hMem == 0 {
		return ""
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(hMem)

	size, _, _ := procGlobalSize.Call(hMem)
	maxChars := int(min(size/2, 256*1024))
	u16 := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), maxChars)
	n := 0
	for n < maxChars && u16[n] != 0 {
		n++
	}
	return string(utf16.Decode(u16[:n]))
}

func pngClipboardFormat() uintptr {
	name, _ := syscall.UTF16PtrFromString("PNG")
	fmtID, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(name)))
	return fmtID
}

func readClipboardBytes(format uintptr, limit int) []byte {
	if format == 0 {
		return nil
	}
	hMem, _, _ := procGetClipboardData.Call(format)
	if hMem == 0 {
		return nil
	}
	size, _, _ := procGlobalSize.Call(hMem)
	if size == 0 || size > uintptr(limit) {
		return nil
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return nil
	}
	defer procGlobalUnlock.Call(hMem)
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(size))...)
}

func hasPNGSignature(data []byte) bool {
	return len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n"
}

func ReadClipboardImagePNG() ([]byte, bool) {
	var pngBytes, dib []byte
	func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if r, _, _ := procOpenClipboard.Call(0); r == 0 {
			return
		}
		defer procCloseClipboard.Call()
		pngBytes = readClipboardBytes(pngClipboardFormat(), clipboardImageMaxBytes)
		if !hasPNGSignature(pngBytes) {
			dib = readClipboardBytes(cfDIB, winclipboard.MaxDIBBytes)
			pngBytes = nil
		}
	}()
	if pngBytes == nil {
		pngBytes = winclipboard.PNGFromDIB(dib, clipboardImageMaxBytes)
	}
	return pngBytes, len(pngBytes) != 0
}

func clipboardMemory(data []byte) uintptr {
	if len(data) == 0 {
		return 0
	}
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if hMem == 0 {
		return 0
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return 0
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(data)), data)
	procGlobalUnlock.Call(hMem)
	return hMem
}

func WriteClipboardImagePNG(pngBytes []byte) bool {
	if len(pngBytes) > clipboardImageMaxBytes || !hasPNGSignature(pngBytes) {
		return false
	}
	dib := winclipboard.DIBFromPNG(pngBytes)
	formats := [...]struct {
		format, handle uintptr
	}{
		{pngClipboardFormat(), 0},
		{cfDIB, clipboardMemory(dib)},
	}
	if formats[0].format != 0 {
		formats[0].handle = clipboardMemory(pngBytes)
	}
	defer func() {
		for _, item := range formats {
			if item.handle != 0 {
				procGlobalFree.Call(item.handle)
			}
		}
	}()
	if formats[0].handle == 0 && formats[1].handle == 0 {
		return false
	}

	published := false
	runIsolatedClipboardThread(func() {
		class, _ := syscall.UTF16PtrFromString("STATIC")
		const hwndMessage = ^uintptr(2)
		hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, 0, 0)
		if hwnd == 0 {
			return
		}
		defer procDestroyWindow.Call(hwnd)
		if r, _, _ := procOpenClipboard.Call(hwnd); r == 0 {
			return
		}
		defer procCloseClipboard.Call()
		if ok, _, _ := procEmptyClipboard.Call(); ok == 0 {
			return
		}
		for i, item := range formats {
			if item.handle == 0 {
				continue
			}
			if result, _, _ := procSetClipboardData.Call(item.format, item.handle); result != 0 {
				formats[i].handle = 0 // Windows now owns this allocation.
				published = true
			}
		}
	})
	return published
}
