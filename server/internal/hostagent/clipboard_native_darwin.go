//go:build darwin && cgo

package hostagent

/*
#cgo LDFLAGS: -framework ImageIO
#include <stdlib.h>
#include "clipboard_darwin.h"
*/
import "C"

import (
	"sync"
	"unsafe"
)

var macClipCache struct {
	mu        sync.Mutex
	textCount int64
	textValid bool
	text      string
	imgCount  int64
	imgValid  bool
	img       []byte
}

func WriteClipboardText(text string) bool {
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	macClipCache.mu.Lock()
	defer macClipCache.mu.Unlock()
	if C.xdesk_mac_clipboard_write_text(cs) == 0 {
		return false
	}
	cnt := int64(C.xdesk_mac_clipboard_change_count())
	macClipCache.textCount = cnt
	macClipCache.textValid = true
	macClipCache.text = text
	return true
}

func clipboardRevision() uint64 {
	return uint64(C.xdesk_mac_clipboard_change_count())
}

func ReadClipboardText() string {
	macClipCache.mu.Lock()
	defer macClipCache.mu.Unlock()
	cnt := int64(C.xdesk_mac_clipboard_change_count())
	if macClipCache.textValid && macClipCache.textCount == cnt {
		return macClipCache.text
	}

	cs := C.xdesk_mac_clipboard_read_text()
	var s string
	if cs != nil {
		s = C.GoString(cs)
		C.free(unsafe.Pointer(cs))
	}
	afterCnt := int64(C.xdesk_mac_clipboard_change_count())
	if afterCnt == cnt {
		macClipCache.textCount = cnt
		macClipCache.textValid = true
		macClipCache.text = s
	}
	return s
}

func ReadClipboardImagePNG() ([]byte, bool) {
	macClipCache.mu.Lock()
	defer macClipCache.mu.Unlock()
	cnt := int64(C.xdesk_mac_clipboard_change_count())
	if macClipCache.imgValid && macClipCache.imgCount == cnt {
		if len(macClipCache.img) == 0 {
			return nil, false
		}
		out := make([]byte, len(macClipCache.img))
		copy(out, macClipCache.img)
		return out, true
	}

	var outLen C.int
	ptr := C.xdesk_mac_clipboard_read_png(C.int(clipboardImageMaxBytes), &outLen)
	var data []byte
	if ptr != nil && outLen > 0 {
		data = C.GoBytes(unsafe.Pointer(ptr), outLen)
	}
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
	afterCnt := int64(C.xdesk_mac_clipboard_change_count())
	if afterCnt == cnt {
		macClipCache.imgCount = cnt
		macClipCache.imgValid = true
		macClipCache.img = data
	}
	if len(data) == 0 {
		return nil, false
	}
	out := make([]byte, len(data))
	copy(out, data)
	return out, true
}

func WriteClipboardImagePNG(pngBytes []byte) bool {
	if len(pngBytes) == 0 || len(pngBytes) > clipboardImageMaxBytes {
		return false
	}
	macClipCache.mu.Lock()
	defer macClipCache.mu.Unlock()
	ok := C.xdesk_mac_clipboard_write_png((*C.uint8_t)(unsafe.Pointer(&pngBytes[0])), C.int(len(pngBytes))) != 0
	if !ok {
		return false
	}
	cnt := int64(C.xdesk_mac_clipboard_change_count())
	cp := make([]byte, len(pngBytes))
	copy(cp, pngBytes)
	macClipCache.imgCount = cnt
	macClipCache.imgValid = true
	macClipCache.img = cp
	return true
}
