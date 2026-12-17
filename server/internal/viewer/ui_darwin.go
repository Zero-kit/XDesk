//go:build darwin && cgo

package viewer

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework QuartzCore -framework IOSurface -framework Carbon
#include <stdlib.h>
#include "ui_darwin.h"
*/
import "C"

import (
	"sync"
	"unsafe"
)

var (
	uiMu      sync.RWMutex
	uiSession *Session
)

//export xdeskViewerOnMouseMove
func xdeskViewerOnMouseMove(nx, ny C.double) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendMouseAbs(float64(nx), float64(ny))
	}
}

//export xdeskViewerOnMouseButton
func xdeskViewerOnMouseButton(btn, down C.int, nx, ny C.double) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendMouseButton(int(btn), down != 0, float64(nx), float64(ny))
	}
}

//export xdeskViewerOnWheel
func xdeskViewerOnWheel(delta C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendMouseWheel(int(delta))
	}
}

//export xdeskViewerOnKey
func xdeskViewerOnKey(vk, down C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendKey(uint16(vk), down != 0)
	}
}

//export xdeskViewerOnPrefs
func xdeskViewerOnPrefs(quality *C.char, fps C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendStreamPrefs(C.GoString(quality), int(fps))
	}
}

//export xdeskViewerOnShortcut
func xdeskViewerOnShortcut(combo *C.char) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendShortcut(C.GoString(combo))
	}
}

//export xdeskViewerOnRequestKeyframe
func xdeskViewerOnRequestKeyframe() {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.RequestKeyframe()
	}
}

//export xdeskViewerOnWindowClosed
func xdeskViewerOnWindowClosed() {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		go s.Close()
	}
}

func EnqueueNativeFrame(annexB []byte, isHEVC bool) {
	if len(annexB) == 0 {
		return
	}
	flag := C.int(0)
	if isHEVC {
		flag = 1
	}
	C.xdesk_viewer_enqueue_frame((*C.uint8_t)(unsafe.Pointer(&annexB[0])), C.int(len(annexB)), flag)
}

func SetNativeStatus(statusText, statsText string) {
	var cStatus, cStats *C.char
	if statusText != "\x00" {
		cStatus = C.CString(statusText)
		defer C.free(unsafe.Pointer(cStatus))
	}
	if statsText != "\x00" {
		cStats = C.CString(statsText)
		defer C.free(unsafe.Pointer(cStats))
	}
	C.xdesk_viewer_set_status(cStatus, cStats)
}

func SetNativeCursorShape(shape string) {
	cShape := C.CString(shape)
	defer C.free(unsafe.Pointer(cShape))
	C.xdesk_viewer_set_cursor_shape(cShape)
}

func SetNativeVideoRotation(degrees int) {
	C.xdesk_viewer_set_rotation(C.int(degrees))
}

func RunNativeUI(title string, s *Session) {
	uiMu.Lock()
	uiSession = s
	uiMu.Unlock()
	defer func() {
		uiMu.Lock()
		if uiSession == s {
			uiSession = nil
		}
		uiMu.Unlock()
	}()

	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	C.xdesk_viewer_run(cTitle)
}

func StopNativeUI() {
	C.xdesk_viewer_stop()
}
