// Test-only ABI peer. Return tiny synthetic AVC access units to exercise the
// Host's real loader, restricted FD, bitrate channel and session callbacks.
#include "xdesk_wayland.h"
#include <stdlib.h>
#include <unistd.h>

struct XDeskWayland { int rate, sent; };

int xdesk_media_abi_version(void) { return XDESK_MEDIA_ABI_VERSION; }

XDeskWayland *xdesk_wayland_open(int fd, uint32_t node, const XDeskEncConfig *cfg) {
    char marker;
    if (read(fd, &marker, 1) != 1 || marker != 'P' || node != 17 ||
        cfg->fps != 30 || cfg->bitrate_kbps != 2400 ||
        cfg->codec != XDESK_CODEC_H264 || cfg->prefer_backend != XDESK_BACKEND_VAAPI)
        return NULL;
    XDeskWayland *s = calloc(1, sizeof(*s));
    if (s) s->rate = cfg->bitrate_kbps;
    return s;
}

int xdesk_wayland_next(XDeskWayland *s, int64_t pts, int force, XDeskEncodedPacket *pkt) {
    static const uint8_t key[] = {0,0,1,0x67,1,0,0,1,0x68,1,0,0,1,0x65,1};
    if (pts == 0) return XDESK_ERR_AGAIN;
    if (s->sent < 2 && (!force || s->rate != (s->sent ? 1800 : 2400)))
        return XDESK_ERR_ENCODE_FAILED;
    s->sent++;
    *pkt = (XDeskEncodedPacket){.data=key, .size=sizeof(key), .pts=pts, .is_keyframe=1};
    return XDESK_OK;
}

int xdesk_wayland_retune(XDeskWayland *s, int32_t kbps) {
    s->rate = kbps;
    return XDESK_OK;
}

void xdesk_wayland_close(XDeskWayland *s) { free(s); }
