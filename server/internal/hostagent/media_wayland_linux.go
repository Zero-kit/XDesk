//go:build linux && !android && cgo

package hostagent

/*
#include <dlfcn.h>
#include <stdlib.h>
#include "xdesk_wayland.h"

typedef struct {
    void *lib;
    XDeskWayland *session;
    __typeof__(&xdesk_wayland_open) start;
    __typeof__(&xdesk_wayland_next) next;
    __typeof__(&xdesk_wayland_retune) retune;
    __typeof__(&xdesk_wayland_close) close;
} WaylandMedia;

static void wl_close(WaylandMedia *m) {
    if (m->session) m->close(m->session);
    if (m->lib) dlclose(m->lib);
    free(m);
}

static WaylandMedia *wl_load(const char *path) {
    WaylandMedia *m = calloc(1, sizeof(*m));
    if (!m) return NULL;
    m->lib = dlopen(path, RTLD_NOW | RTLD_LOCAL);
    if (!m->lib) goto fail;
    __typeof__(&xdesk_media_abi_version) version = dlsym(m->lib, "xdesk_media_abi_version");
    m->start = dlsym(m->lib, "xdesk_wayland_open");
    m->next = dlsym(m->lib, "xdesk_wayland_next");
    m->retune = dlsym(m->lib, "xdesk_wayland_retune");
    m->close = dlsym(m->lib, "xdesk_wayland_close");
    if (version && version() == XDESK_MEDIA_ABI_VERSION && m->start && m->next && m->retune && m->close) return m;
fail:
    wl_close(m);
    return NULL;
}

static int wl_start(WaylandMedia *m, int fd, uint32_t node, int fps, int rate) {
    XDeskEncConfig cfg = {.fps=fps, .bitrate_kbps=rate, .gop_frames=fps < 8 ? 15 : fps*2,
        .codec=XDESK_CODEC_H264, .prefer_backend=XDESK_BACKEND_VAAPI};
    m->session = m->start(fd, node, &cfg);
    return m->session != NULL;
}

static int wl_next(WaylandMedia *m, int64_t pts, int force, XDeskEncodedPacket *pkt) {
    return m->next(m->session, pts, force, pkt);
}
static int wl_rate(WaylandMedia *m, int rate) { return m->retune(m->session, rate); }
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"unsafe"
)

func waylandMediaEnabled() bool { return os.Getenv("XDESK_MEDIA_WAYLAND") == "1" }

type waylandMedia struct{ handle *C.WaylandMedia }

func runWaylandMedia(ctx context.Context, p *waylandPortal, track SampleWriter, fps, rate int) error {
	ctrl := controls(ctx)
	path := mediaLibraryPath()
	if path == "" || fps < 1 || fps > 144 || ctrl.hdr10 || ctrl.chroma444 {
		return errors.New("unsupported Wayland media configuration")
	}
	lib := C.CString(path)
	defer C.free(unsafe.Pointer(lib))
	handle := C.wl_load(lib)
	if handle == nil {
		return errors.New("missing Wayland media exports or incompatible ABI")
	}
	defer C.wl_close(handle)
	fd, err := p.pipewireFD()
	if err != nil {
		return err
	}
	rate = ctrl.openBitrate(rate)
	ok := C.wl_start(handle, C.int(fd.Fd()), C.uint32_t(p.node), C.int(fps), C.int(rate))
	fd.Close() // the library duplicates the restricted descriptor
	if ok == 0 {
		return errors.New("VAAPI or authorized PipeWire stream unavailable")
	}
	// Wayland negotiates AVC, including the software fallback. Cursor
	// metadata is handled by the existing portal observer on a separate fd.
	ctrl.remoteCursor = p.cursorMode == portalCursorEmbedded
	ctx = context.WithValue(ctx, captureControlKey{}, ctrl)
	return runMediaSession(ctx, track, waylandMedia{handle}, codecH264, fps, 0, &rate)
}

func (src waylandMedia) pipeline() string {
	return "Wayland + PipeWire DMA-BUF + xdesk_media (h264_vaapi)"
}

func (src waylandMedia) retune(rate int) bool {
	return C.wl_rate(src.handle, C.int(rate)) == C.XDESK_OK
}

func (src waylandMedia) encode(pts int64, force bool) ([]byte, error) {
	var pkt C.XDeskEncodedPacket
	var key C.int
	if force {
		key = 1
	}
	rc := C.wl_next(src.handle, C.int64_t(pts), key, &pkt)
	if rc == C.XDESK_ERR_AGAIN {
		return nil, nil
	}
	if rc != C.XDESK_OK || pkt.data == nil || pkt.size == 0 || pkt.size > 64<<20 {
		return nil, fmt.Errorf("Wayland DMA-BUF encoder status %d, packet size %d", rc, pkt.size)
	}
	return C.GoBytes(unsafe.Pointer(pkt.data), C.int(pkt.size)), nil
}
