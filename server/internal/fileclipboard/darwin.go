//go:build darwin && cgo

package fileclipboard

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework CoreFoundation
#include <stdint.h>
#include <stdlib.h>
long xdesk_file_clip_sequence(void);
char *xdesk_file_clip_read(void);
int xdesk_file_clip_offer(uint64_t generation, int count);
void xdesk_file_clip_service(void);
*/
import "C"

import (
	"encoding/json"
	"runtime"
	"sync"
	"time"
	"unsafe"
)

var macClipboard struct {
	sync.Mutex
	once       sync.Once
	request    latestOffer[macOffer]
	query      chan func()
	generation uint64
	load       func() ([]string, error)
}

type macOffer struct {
	count  int
	active func() bool
	load   func() ([]string, error)
}

func Available() bool { return true }

func startMacClipboard() {
	macClipboard.once.Do(func() {
		macClipboard.request.ready = make(chan macOffer, 1)
		macClipboard.query = make(chan func())
		go runMacClipboard()
	})
}

func Sequence() uint64 {
	startMacClipboard()
	result := make(chan uint64, 1)
	if !scheduleMacQuery(func() { result <- uint64(C.xdesk_file_clip_sequence()) }) {
		return 0
	}
	return <-result
}

func ReadFiles() ([]string, bool) {
	startMacClipboard()
	result := make(chan []string, 1)
	if !scheduleMacQuery(func() {
		raw := C.xdesk_file_clip_read()
		if raw == nil {
			result <- nil
			return
		}
		defer C.free(unsafe.Pointer(raw))
		var files []string
		if err := json.Unmarshal([]byte(C.GoString(raw)), &files); err != nil {
			result <- nil
			return
		}
		result <- files
	}) {
		return nil, false
	}
	files := <-result
	return files, files != nil
}

func scheduleMacQuery(query func()) bool {
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case macClipboard.query <- query:
		return true
	case <-timer.C:
		return false
	}
}

func Offer(names []string, active func() bool, load func() ([]string, error)) {
	startMacClipboard()
	macClipboard.request.post(active, macOffer{count: len(names), active: active, load: load})
}

func runMacClipboard() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	timer := time.NewTicker(15 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case query := <-macClipboard.query:
			query()
		case offer := <-macClipboard.request.ready:
			if !offer.active() {
				continue
			}
			macClipboard.Lock()
			macClipboard.generation++
			generation := macClipboard.generation
			macClipboard.load = offer.load
			macClipboard.Unlock()
			C.xdesk_file_clip_offer(C.uint64_t(generation), C.int(offer.count))
		case <-timer.C:
			C.xdesk_file_clip_service()
		}
	}
}

//export xdeskFileClipResolve
func xdeskFileClipResolve(generation C.uint64_t, index C.int) *C.char {
	macClipboard.Lock()
	load := macClipboard.load
	if macClipboard.generation != uint64(generation) {
		load = nil
	}
	macClipboard.Unlock()
	if load == nil {
		return nil
	}
	files, err := load()
	if err != nil || index < 0 || int(index) >= len(files) {
		return nil
	}
	return C.CString(files[index])
}
