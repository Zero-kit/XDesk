//go:build windows

package hostagent

import (
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const (
	cfUnicodeText = 13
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

func ReadClipboardImagePNG() ([]byte, bool) {
	fmtID := pngClipboardFormat()
	if fmtID == 0 {
		return nil, false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := procOpenClipboard.Call(0); r == 0 {
		return nil, false
	}
	defer procCloseClipboard.Call()
	hMem, _, _ := procGetClipboardData.Call(fmtID)
	if hMem == 0 {
		return nil, false
	}
	size, _, _ := procGlobalSize.Call(hMem)
	if size == 0 || size > clipboardImageMaxBytes {
		return nil, false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return nil, false
	}
	defer procGlobalUnlock.Call(hMem)
	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(size))
	out := make([]byte, len(src))
	copy(out, src)
	if len(out) < 8 || string(out[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, false
	}
	return out, true
}

func WriteClipboardImagePNG(pngBytes []byte) bool {
	if len(pngBytes) == 0 || len(pngBytes) > clipboardImageMaxBytes {
		return false
	}
	fmtID := pngClipboardFormat()
	if fmtID == 0 {
		return false
	}
	okOut := false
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

		hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(pngBytes)))
		if hMem == 0 {
			return
		}
		ptr, _, _ := procGlobalLock.Call(hMem)
		if ptr == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(pngBytes))
		copy(dst, pngBytes)
		procGlobalUnlock.Call(hMem)

		if ok, _, _ := procEmptyClipboard.Call(); ok == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		if r, _, _ := procSetClipboardData.Call(fmtID, hMem); r == 0 {
			procGlobalFree.Call(hMem)
			return
		}
		okOut = true
	})
	return okOut
}
