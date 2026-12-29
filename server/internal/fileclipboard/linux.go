//go:build linux && !android && cgo

package fileclipboard

/*
#cgo pkg-config: xcb
#include <stdlib.h>
int xdesk_file_clip_init(void);
void xdesk_file_clip_claim(void);
char *xdesk_file_clip_read(void);
int xdesk_file_clip_service(void);
*/
import "C"

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

var xClipboard struct {
	once   sync.Once
	ready  chan struct{}
	jobs   chan func()
	offer  latestOffer[func()]
	ok     atomic.Bool
	load   func() ([]string, error) // X11 thread only
	active func() bool
}

func Available() bool {
	if os.Getenv("DISPLAY") == "" {
		return false
	}
	xClipboard.once.Do(func() {
		xClipboard.ready, xClipboard.jobs = make(chan struct{}), make(chan func())
		xClipboard.offer.ready = make(chan func(), 1)
		go runXClipboard()
	})
	select {
	case <-xClipboard.ready:
		return xClipboard.ok.Load()
	case <-time.After(time.Second):
		return false
	}
}

// X11 owners can update their selection without changing the owner window.
func Sequence() uint64 { return 0 }

func invalidateInactiveOffer() {} // checked on the X11 clipboard thread

func ReadFiles() ([]string, bool) {
	if !Available() {
		return nil, false
	}
	result := make(chan *C.char, 1)
	select {
	case xClipboard.jobs <- func() { result <- C.xdesk_file_clip_read() }:
	case <-time.After(250 * time.Millisecond):
		return nil, false
	}
	raw := <-result
	if raw == nil {
		return nil, false
	}
	defer C.free(unsafe.Pointer(raw))
	var paths []string
	for _, line := range strings.Split(C.GoString(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "copy" || line == "cut" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" || !filepath.IsAbs(u.Path) {
			return nil, true
		}
		paths = append(paths, u.Path)
		if len(paths) > 32 {
			return nil, true
		}
	}
	return paths, true
}

func Offer(_ []string, active func() bool, load func() ([]string, error)) {
	if !Available() {
		return
	}
	xClipboard.offer.post(active, func() {
		if active() {
			xClipboard.load, xClipboard.active = load, active
			C.xdesk_file_clip_claim()
		}
	})
}

func runXClipboard() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	xClipboard.ok.Store(C.xdesk_file_clip_init() != 0)
	close(xClipboard.ready)
	reconnectAt := time.Now().Add(time.Second)
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case job := <-xClipboard.jobs:
			job()
		case offer := <-xClipboard.offer.ready:
			offer()
		case <-ticker.C:
			if xClipboard.active != nil && !xClipboard.active() {
				xClipboard.load, xClipboard.active = nil, nil
			}
			if xClipboard.ok.Load() {
				if C.xdesk_file_clip_service() == 0 {
					xClipboard.load, xClipboard.active = nil, nil
					xClipboard.ok.Store(false)
					reconnectAt = time.Now().Add(time.Second)
				}
			} else if !time.Now().Before(reconnectAt) {
				xClipboard.ok.Store(C.xdesk_file_clip_init() != 0)
				reconnectAt = time.Now().Add(time.Second)
			}
		}
	}
}

//export xdeskXClipResolve
func xdeskXClipResolve(gnome C.int) *C.char {
	if xClipboard.load == nil || xClipboard.active == nil || !xClipboard.active() {
		return nil
	}
	paths, err := xClipboard.load()
	if err != nil || len(paths) == 0 {
		return nil
	}
	var body strings.Builder
	if gnome != 0 {
		body.WriteString("copy\n")
	}
	for _, path := range paths {
		body.WriteString((&url.URL{Scheme: "file", Path: path}).String())
		body.WriteByte('\n')
	}
	return C.CString(body.String())
}
