#include "xdesk_media.h"
#include <limits.h>
#include <stdio.h>
#include <string.h>

#define CHECK(expr) do { if (!(expr)) { \
    fprintf(stderr, "line %d: %s\n", __LINE__, #expr); return 1; \
} } while (0)

int main(void) {
    XDeskEncCandidate candidates[32];
    int count = xdesk_enc_probe(candidates, 32);
    CHECK(count > 0 && count == xdesk_enc_probe(NULL, 0));
    int found = 0;
    for (int i = 0; i < count; i++) {
        if (candidates[i].backend == XDESK_BACKEND_OPENH264) {
            CHECK(candidates[i].codec == XDESK_CODEC_H264);
            found++;
        }
    }
    CHECK(found == 1);

    XDeskEncConfig cfg = {
        .width = 320, .height = 240, .fps = 60, .bitrate_kbps = 5000,
        .prefer_backend = XDESK_BACKEND_OPENH264, .codec = XDESK_CODEC_H264
    };
    cfg.hdr10 = 1;
    CHECK(!xdesk_enc_open(&cfg));
    cfg.hdr10 = 0;
    cfg.fps = 0;
    CHECK(!xdesk_enc_open(&cfg));
    cfg.fps = 1;
    cfg.bitrate_kbps = INT_MAX;
    CHECK(!xdesk_enc_open(&cfg));

    static uint8_t y[320 * 240], uv[320 * 120];
    memset(uv, 128, sizeof(uv));
    const struct { int kbps, fps, bits; } rates[] = {
        {5000, 30, 166667}, {5000, 60, 83334}, {500, 60, 64000}
    };
    for (size_t i = 0; i < sizeof(rates)/sizeof(rates[0]); ++i) {
        cfg.fps = rates[i].fps;
        cfg.bitrate_kbps = rates[i].kbps;
        XDeskEncContext *ctx = xdesk_enc_open(&cfg);
        CHECK(ctx);
        XDeskEncCaps caps;
        memset(&caps, 1, sizeof(caps));
        CHECK(xdesk_enc_get_caps(ctx, &caps) == XDESK_ERR_AGAIN && !caps.encoder.name[0]);
        CHECK(xdesk_enc_set_bitrate(ctx, 0) == XDESK_ERR_INVALID_ARG);
        CHECK(xdesk_enc_set_bitrate(ctx, cfg.bitrate_kbps) == XDESK_OK);
        XDeskEncodedPacket pkt;
        CHECK(xdesk_enc_encode_nv12(ctx, y, 1, uv, 320, 0, &pkt) == XDESK_ERR_INVALID_ARG);
        CHECK(xdesk_enc_get_caps(ctx, &caps) == XDESK_ERR_AGAIN);
        CHECK(xdesk_enc_encode_nv12(ctx, y, 320, uv, 320, 0, &pkt) == XDESK_OK);
        CHECK(pkt.data && pkt.size > 0 && pkt.is_keyframe && !pkt.hdr10);
        CHECK(xdesk_enc_get_caps(ctx, &caps) == XDESK_OK);
        CHECK(caps.encoder.backend == cfg.prefer_backend && caps.encoder.codec == cfg.codec);
        CHECK(caps.width == cfg.width && caps.height == cfg.height && caps.fps == cfg.fps);
        CHECK(!caps.hdr10 && !caps.chroma_444 && caps.vbv_bits == rates[i].bits);
        const uint8_t first = pkt.data[0];
        CHECK(xdesk_enc_set_bitrate(ctx, 6000) == XDESK_OK);
        CHECK(pkt.data[0] == first);
        CHECK(xdesk_enc_get_caps(ctx, &caps) == XDESK_ERR_AGAIN);
        CHECK(xdesk_enc_encode_nv12(ctx, y, 320, uv, 320, 1, &pkt) == XDESK_OK);
        CHECK(pkt.is_keyframe && pkt.size && pkt.pts == 1);
        CHECK(xdesk_enc_get_caps(ctx, &caps) == XDESK_OK);
        CHECK(caps.vbv_bits == 6000000 / cfg.fps);
        CHECK(xdesk_enc_set_bitrate(ctx, INT_MAX) == XDESK_ERR_INVALID_ARG);
        CHECK(xdesk_enc_encode_nv12(ctx, y, 320, uv, 320, 2, &pkt) == XDESK_OK);
        xdesk_enc_close(ctx);
    }
    return 0;
}
