//go:build windows

package fileclipboard

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cfDrop             = 15
	wmRenderFormat     = 0x0305
	wmDestroyClipboard = 0x0307
	wmClipboardWork    = 0x8001
)

var (
	userDLL        = windows.NewLazySystemDLL("user32.dll")
	kernelDLL      = windows.NewLazySystemDLL("kernel32.dll")
	shellDLL       = windows.NewLazySystemDLL("shell32.dll")
	open           = userDLL.NewProc("OpenClipboard")
	closeBoard     = userDLL.NewProc("CloseClipboard")
	empty          = userDLL.NewProc("EmptyClipboard")
	hasFormat      = userDLL.NewProc("IsClipboardFormatAvailable")
	getData        = userDLL.NewProc("GetClipboardData")
	setData        = userDLL.NewProc("SetClipboardData")
	register       = userDLL.NewProc("RegisterClipboardFormatW")
	sequence       = userDLL.NewProc("GetClipboardSequenceNumber")
	dragQuery      = shellDLL.NewProc("DragQueryFileW")
	alloc          = kernelDLL.NewProc("GlobalAlloc")
	free           = kernelDLL.NewProc("GlobalFree")
	lock           = kernelDLL.NewProc("GlobalLock")
	unlock         = kernelDLL.NewProc("GlobalUnlock")
	markerOnce     sync.Once
	marker         uintptr
	ownerOnce      sync.Once
	ownerJobs      latestOffer[func(uintptr)]
	ownerReady     chan struct{}
	ownerOK        bool
	ownerWindow    atomic.Uintptr
	postMessage    = userDLL.NewProc("PostMessageW")
	clipboardOwner = userDLL.NewProc("GetClipboardOwner")
	currentOffer   *windowsOffer // accessed only on the clipboard window thread
)

type point struct{ x, y int32 }
type windowMessage struct {
	hwnd      uintptr
	message   uint32
	wp, lp    uintptr
	timestamp uint32
	pt        point
	private   uint32
}
type wndClass struct {
	style                            uint32
	proc                             uintptr
	classExtra, windowExtra          int32
	module, icon, cursor, background uintptr
	menuName, name                   *uint16
}

type windowsOffer struct {
	active     func() bool
	load       func() ([]string, error)
	result     chan []string
	files      []string
	retryUntil time.Time
	retryAt    time.Time
}

func wakeClipboardOwner() {
	if hwnd := ownerWindow.Load(); hwnd != 0 {
		postMessage.Call(hwnd, wmClipboardWork, 0, 0)
	}
}

func invalidateInactiveOffer() { wakeClipboardOwner() }

func Available() bool { return true }

func Sequence() uint64 {
	value, _, _ := sequence.Call()
	return uint64(value)
}

func mirroredFormat() uintptr {
	markerOnce.Do(func() {
		name := windows.StringToUTF16Ptr("XDesk.FileClipboard.v1")
		marker, _, _ = register.Call(uintptr(unsafe.Pointer(name)))
	})
	return marker
}

func ReadFiles() ([]string, bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := open.Call(0); ok == 0 {
		return nil, false
	}
	defer closeBoard.Call()
	if tag := mirroredFormat(); tag != 0 {
		if marked, _, _ := hasFormat.Call(tag); marked != 0 {
			return nil, true
		}
	}
	available, _, _ := hasFormat.Call(cfDrop)
	if available == 0 {
		return nil, true
	}
	handle, _, _ := getData.Call(cfDrop)
	if handle == 0 {
		return nil, false
	}
	count, _, _ := dragQuery.Call(handle, 0xffffffff, 0, 0)
	if count == 0 || count > 32 {
		return nil, true
	}
	files := make([]string, 0, count)
	for i := uintptr(0); i < count; i++ {
		n, _, _ := dragQuery.Call(handle, i, 0, 0)
		if n == 0 || n > 32767 {
			return nil, true
		}
		path := make([]uint16, n+1)
		got, _, _ := dragQuery.Call(handle, i, uintptr(unsafe.Pointer(&path[0])), n+1)
		if got != n {
			return nil, false
		}
		files = append(files, windows.UTF16ToString(path))
	}
	return files, true
}

// Offer places a delayed CF_HDROP on the clipboard. Windows requests the file
// list on the owning window when another application actually reads it.
func Offer(_ []string, active func() bool, load func() ([]string, error)) {

	ownerOnce.Do(func() {
		ownerJobs.ready = make(chan func(uintptr), 1)
		ownerReady = make(chan struct{})
		go runOwner()
	})
	<-ownerReady
	if !ownerOK {
		return
	}
	ownerJobs.post(active, func(hwnd uintptr) {
		if !active() {
			return
		}
		tag := mirroredFormat()
		if tag == 0 {
			return
		}
		if ok, _, _ := open.Call(hwnd); ok == 0 {
			return
		}
		defer closeBoard.Call()
		if ok, _, _ := empty.Call(); ok == 0 {
			return
		}
		if h := clipboardMemory([]byte{1}); h != 0 {
			if wrote, _, _ := setData.Call(tag, h); wrote == 0 {
				free.Call(h)
				return
			}
			currentOffer = &windowsOffer{active: active, load: load}
			setData.Call(cfDrop, 0)
		}
	})
	wakeClipboardOwner()
}

func runOwner() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	module, _, _ := kernelDLL.NewProc("GetModuleHandleW").Call(0)
	name := windows.StringToUTF16Ptr("XDeskFileClipboardOwner")
	windowClass := wndClass{module: module, name: name, proc: syscall.NewCallback(ownerProc)}
	if ok, _, _ := userDLL.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&windowClass))); ok == 0 {
		close(ownerReady)
		return
	}
	hwnd, _, _ := userDLL.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, module, 0)
	ownerOK = hwnd != 0
	ownerWindow.Store(hwnd)
	close(ownerReady)
	if hwnd == 0 {
		return
	}
	defer ownerWindow.Store(0)
	getMessage := userDLL.NewProc("GetMessageW")
	dispatch := userDLL.NewProc("DispatchMessageW")
	for {
		var message windowMessage
		result, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) <= 0 {
			return
		}
		dispatch.Call(uintptr(unsafe.Pointer(&message)))
	}
}

func ownerProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmClipboardWork:
		select {
		case job := <-ownerJobs.ready:
			job(hwnd)
		default:
		}
		if offer := currentOffer; offer != nil {
			if offer.active() {
				offer.publishWhenReady(hwnd)
			} else {
				currentOffer = nil
			}
		}
		return 0
	case wmRenderFormat:
		if offer := currentOffer; wParam == cfDrop && offer != nil && offer.active() {
			offer.render()
		}
		return 0
	case wmDestroyClipboard:
		currentOffer = nil
		return 0
	}
	result, _, _ := userDLL.NewProc("DefWindowProcW").Call(hwnd, msg, wParam, lParam)
	return result
}

func (offer *windowsOffer) render() {
	if len(offer.files) == 0 {
		if offer.result == nil {
			result, load := make(chan []string, 1), offer.load
			offer.result = result
			go func() {
				files, err := load()
				if err != nil {
					files = nil
				}
				result <- files
				wakeClipboardOwner()
			}()
		}
		// Windows expects immediate rendering while the requesting app holds
		// the clipboard open. Bound the wait and publish slow transfers later.
		timer := time.NewTimer(200 * time.Millisecond)
		defer timer.Stop()
		select {
		case files := <-offer.result:
			offer.acceptResult(files)
		case <-timer.C:
			return
		}
	}
	if offer.active() && setDropFiles(offer.files) {
		offer.files = nil
	}
}

func (offer *windowsOffer) acceptResult(files []string) {
	offer.result = nil
	offer.files = files
	offer.retryUntil = time.Now().Add(2 * time.Second)
}

func (offer *windowsOffer) publishWhenReady(hwnd uintptr) {
	select {
	case files := <-offer.result:
		offer.acceptResult(files)
	default:
	}
	if len(offer.files) == 0 {
		return
	}
	if owner, _, _ := clipboardOwner.Call(); owner != hwnd {
		return
	}
	if ok, _, _ := open.Call(hwnd); ok == 0 {
		now := time.Now()
		if !now.Before(offer.retryAt) && now.Before(offer.retryUntil) {
			offer.retryAt = now.Add(50 * time.Millisecond)
			time.AfterFunc(50*time.Millisecond, wakeClipboardOwner)
		}
		return
	}
	defer closeBoard.Call()
	if owner, _, _ := clipboardOwner.Call(); owner == hwnd && offer.active() && setDropFiles(offer.files) {
		offer.files = nil
	}
}

func setDropFiles(files []string) bool {
	h, err := dropFiles(files)
	if err != nil {
		return false
	}
	if wrote, _, _ := setData.Call(cfDrop, h); wrote == 0 {
		free.Call(h)
		return false
	}
	return true
}

func clipboardMemory(data []byte) uintptr {
	h, _, _ := alloc.Call(2, uintptr(len(data)))
	if h == 0 {
		return 0
	}
	p, _, _ := lock.Call(h)
	if p == 0 {
		free.Call(h)
		return 0
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(p)), len(data)), data)
	unlock.Call(h)
	return h
}

func dropFiles(files []string) (uintptr, error) {
	if len(files) == 0 {
		return 0, errors.New("empty file clipboard")
	}
	// DROPFILES.pFiles is the byte offset. fWide selects the UTF-16 path list.
	data := make([]byte, 20)
	data[0], data[16] = 20, 1
	for _, path := range files {
		wide, err := windows.UTF16FromString(path)
		if err != nil {
			return 0, err
		}
		for _, c := range wide {
			data = append(data, byte(c), byte(c>>8))
		}
	}
	data = append(data, 0, 0)
	if h := clipboardMemory(data); h != 0 {
		return h, nil
	}
	return 0, errors.New("could not allocate file clipboard")
}
