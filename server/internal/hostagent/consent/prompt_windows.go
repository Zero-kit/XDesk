package consent

import (
	"context"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	enumThreadWindows = user32.NewProc("EnumThreadWindows")
	getClassName      = user32.NewProc("GetClassNameW")
	postMessage       = user32.NewProc("PostMessageW")
	denyCallback      = windows.NewCallback(denyDialog)
)

const (
	idYes     = 6
	idNo      = 7
	wmCommand = 0x0111
)

func denyDialog(hwnd, _ uintptr) uintptr {
	var class [32]uint16
	getClassName.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	if windows.UTF16ToString(class[:]) == "#32770" {
		postMessage.Call(hwnd, wmCommand, idNo, 0)
	}
	return 1
}

func prompt(ctx context.Context, message string) bool {
	if ctx.Err() != nil {
		return false
	}
	text, err := windows.UTF16PtrFromString(message)
	if err != nil {
		return false
	}
	title, _ := windows.UTF16PtrFromString("XDesk")
	// Keep the dialog on a dedicated thread until cancellation has drained.
	// Cancellation can race with creation, so retry until MessageBox returns.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	tid := windows.GetCurrentThreadId()
	done := make(chan struct{})
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			enumThreadWindows.Call(uintptr(tid), denyCallback, 0)
			select {
			case <-done:
				return
			case <-ticker.C:
			}
		}
	})
	answer, err := windows.MessageBox(0, text, title, windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND)
	close(done)
	if !stop() {
		<-stopped
	}
	return ctx.Err() == nil && err == nil && answer == idYes
}
