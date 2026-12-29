#pragma once
#include <dlfcn.h>
#include <stdlib.h>
#include "xdesk_media.h"

// Keep the dynamic loader and each encoder lifetime paired. No process-wide
// symbol cache or mandatory media dependency in the desktop binary.
typedef struct {
    void *library;
    XDeskEncContext *ctx;
    __typeof__(&xdesk_enc_close) close;
    __typeof__(&xdesk_enc_get_caps) caps;
    __typeof__(&xdesk_enc_encode_nv12) encode;
    __typeof__(&xdesk_enc_set_bitrate) bitrate;
    __typeof__(&xdesk_enc_request_keyframe) request;
} MediaLibrary;

static void media_close(MediaLibrary *m) {
    if (!m) return;
    if (m->ctx) m->close(m->ctx);
    if (m->library) dlclose(m->library);
    free(m);
}

static MediaLibrary *media_open(const char *path, const XDeskEncConfig *cfg) {
    MediaLibrary *m = calloc(1, sizeof(*m));
    if (!m) return NULL;
    m->library = dlopen(path, RTLD_NOW | RTLD_LOCAL);
    if (!m->library) goto fail;
    __typeof__(&xdesk_media_abi_version) version = dlsym(m->library, "xdesk_media_abi_version");
    __typeof__(&xdesk_enc_open) open_encoder = dlsym(m->library, "xdesk_enc_open");
    m->close = dlsym(m->library, "xdesk_enc_close");
    m->caps = dlsym(m->library, "xdesk_enc_get_caps");
    m->encode = dlsym(m->library, "xdesk_enc_encode_nv12");
    m->bitrate = dlsym(m->library, "xdesk_enc_set_bitrate");
    m->request = dlsym(m->library, "xdesk_enc_request_keyframe");
    if (!version || version() != XDESK_MEDIA_ABI_VERSION || !open_encoder ||
        !m->close || !m->caps || !m->encode || !m->bitrate || !m->request) goto fail;
    m->ctx = open_encoder(cfg);
    if (m->ctx) return m;
fail:
    media_close(m);
    return NULL;
}

static int media_caps(MediaLibrary *m, XDeskEncCaps *caps) { return m->caps(m->ctx, caps); }
static int media_retune(MediaLibrary *m, int rate) { return m->bitrate(m->ctx, rate); }
static int media_encode(MediaLibrary *m, const uint8_t *data, int w, int h,
                        int64_t pts, int force, XDeskEncodedPacket *pkt) {
    if (force) m->request(m->ctx);
    return m->encode(m->ctx, data, w, data + w*h, w, pts, pkt);
}
