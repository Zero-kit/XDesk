/*
 * xdesk_media_libav.c - Thin C11 LGPL libavcodec + libavutil encoder wrapper.
 *
 * Strictly LGPL-only: zero GPL encoders (no libx264, no libx265).
 * Supports hardware encoders (NVENC, AMF, QSV, VAAPI) and Cisco OpenH264.
 */

#include "xdesk_media.h"

#include <errno.h>
#include <limits.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#if defined(_WIN32)
#  define COBJMACROS
#  include <windows.h>
#  include <libavutil/hwcontext_d3d11va.h>
#endif

#include "xdesk_media_policy.h"
#include <libavutil/buffer.h>
#include <libavutil/dict.h>
#include <libavutil/error.h>
#include <libavutil/frame.h>
#include <libavutil/hwcontext.h>
#include <libavutil/log.h>
#include <libavutil/pixfmt.h>

typedef struct XDeskEncoderSpec {
    const char  *name;
    XDeskCodec   codec;
    XDeskBackend backend;
    int32_t      intra_refresh;
    int32_t      chroma_444;
    int32_t      hdr10;
} XDeskEncoderSpec;

/*
 * Pure LGPL encoder catalog. Ordering reflects preferred hardware priority on
 * the target platform; xdesk_enc_open() filters by codec, chroma, HDR10, and
 * prefer_backend.
 */
static const XDeskEncoderSpec kEncoderCatalog[] = {
    /* NVIDIA NVENC */
    { "h264_nvenc",  XDESK_CODEC_H264, XDESK_BACKEND_NVENC,    1, 1, 0 },
    { "hevc_nvenc",  XDESK_CODEC_HEVC, XDESK_BACKEND_NVENC,    1, 1, 1 },
    { "av1_nvenc",   XDESK_CODEC_AV1,  XDESK_BACKEND_NVENC,    1, 0, 1 },
    /* AMD AMF */
    { "h264_amf",    XDESK_CODEC_H264, XDESK_BACKEND_AMF,      1, 0, 0 },
    { "hevc_amf",    XDESK_CODEC_HEVC, XDESK_BACKEND_AMF,      1, 0, 1 },
    { "av1_amf",     XDESK_CODEC_AV1,  XDESK_BACKEND_AMF,      1, 0, 1 },
    /* Intel QSV / oneVPL */
    { "h264_qsv",    XDESK_CODEC_H264, XDESK_BACKEND_QSV,      1, 0, 0 },
    { "hevc_qsv",    XDESK_CODEC_HEVC, XDESK_BACKEND_QSV,      1, 0, 1 },
    { "av1_qsv",     XDESK_CODEC_AV1,  XDESK_BACKEND_QSV,      1, 0, 1 },
    /* Linux VAAPI */
    { "h264_vaapi",  XDESK_CODEC_H264, XDESK_BACKEND_VAAPI,    1, 0, 0 },
    { "hevc_vaapi",  XDESK_CODEC_HEVC, XDESK_BACKEND_VAAPI,    1, 0, 1 },
    { "av1_vaapi",   XDESK_CODEC_AV1,  XDESK_BACKEND_VAAPI,    0, 0, 1 },
    /* Cisco OpenH264 software fallback (Constrained Baseline H.264 4:2:0 SDR) */
    { "libopenh264", XDESK_CODEC_H264, XDESK_BACKEND_OPENH264, 0, 0, 0 },
};

static const size_t kEncoderCatalogCount =
    sizeof(kEncoderCatalog) / sizeof(kEncoderCatalog[0]);

struct XDeskEncContext {
    AVCodecContext        *avctx;
    AVBufferRef           *d3d_pool; // capture surfaces before the optional QSV mapping
    AVFrame               *frame;
    AVPacket              *pkt;
    XDeskEncConfig         cfg;
    XDeskEncCaps           caps;
    int                    produced_packet;
    enum AVPixelFormat     input_pix_fmt;
    volatile long          force_keyframe;
    uint8_t               *out_buf;
    size_t                 out_cap;
    XDeskInvalidateRefHook invalidate_hook;
    void                  *invalidate_user_data;
};

static void atomic_set_flag(volatile long *flag, long value) {
#if defined(_WIN32)
    InterlockedExchange(flag, value);
#else
    __atomic_store_n(flag, value, __ATOMIC_RELEASE);
#endif
}

static long atomic_take_flag(volatile long *flag) {
#if defined(_WIN32)
    return InterlockedExchange(flag, 0);
#else
    return __atomic_exchange_n(flag, 0, __ATOMIC_ACQ_REL);
#endif
}

static XDeskEncCandidate candidate(const XDeskEncoderSpec *spec) {
    XDeskEncCandidate result = {0};
    strncpy(result.name, spec->name, sizeof(result.name) - 1);
    result.codec = spec->codec;
    result.backend = spec->backend;
    return result;
}

static int backend_supported_on_platform(XDeskBackend backend) {
#if defined(_WIN32)
    return backend == XDESK_BACKEND_NVENC ||
           backend == XDESK_BACKEND_AMF ||
           backend == XDESK_BACKEND_QSV ||
           backend == XDESK_BACKEND_OPENH264;
#elif defined(__linux__)
    return backend == XDESK_BACKEND_NVENC ||
           backend == XDESK_BACKEND_VAAPI ||
           backend == XDESK_BACKEND_QSV ||
           backend == XDESK_BACKEND_OPENH264;
#else
    return backend == XDESK_BACKEND_OPENH264;
#endif
}

static int spec_matches_config(const XDeskEncoderSpec *spec, const XDeskEncConfig *cfg) {
    if (spec->codec != cfg->codec) {
        return 0;
    }
    if (cfg->chroma_444 && !spec->chroma_444) {
        return 0;
    }
    if (cfg->hdr10 && !spec->hdr10) {
        return 0;
    }
    if (cfg->prefer_backend != XDESK_BACKEND_AUTO && spec->backend != cfg->prefer_backend) {
        return 0;
    }
    if (!backend_supported_on_platform(spec->backend) || (cfg->intra_refresh && !spec->intra_refresh)) {
        return 0;
    }
    return 1;
}

static enum AVPixelFormat choose_pixel_format(const XDeskEncoderSpec *spec, const XDeskEncConfig *cfg) {
    if (cfg->hw_frames_ctx == NULL) {
        /* The host-memory entry point accepts only 8-bit NV12. */
        if (cfg->chroma_444 || cfg->hdr10)
            return AV_PIX_FMT_NONE;
        if (spec->backend == XDESK_BACKEND_VAAPI) return AV_PIX_FMT_VAAPI;
        return spec->backend == XDESK_BACKEND_OPENH264 ? AV_PIX_FMT_YUV420P : AV_PIX_FMT_NV12;
    }
    const AVBufferRef *ref = cfg->hw_frames_ctx;
    const AVHWFramesContext *hw = (const AVHWFramesContext *)ref->data;
    if (!hw || spec->backend == XDESK_BACKEND_OPENH264 ||
        hw->width < cfg->width || hw->height < cfg->height)
        return AV_PIX_FMT_NONE;
    enum AVPixelFormat expected = cfg->hdr10 ? AV_PIX_FMT_P010LE :
                                  cfg->chroma_444 ? AV_PIX_FMT_YUV444P : AV_PIX_FMT_NV12;
    return hw->sw_format == expected ? hw->format : AV_PIX_FMT_NONE;
}

static void apply_backend_options(
    const XDeskEncoderSpec *spec,
    const XDeskEncConfig   *cfg,
    AVDictionary          **opts
) {
    switch (spec->backend) {
    case XDESK_BACKEND_NVENC:
        av_dict_set(opts, "preset", "p1", 0);
        av_dict_set(opts, "tune", "ull", 0);
        av_dict_set(opts, "zerolatency", "1", 0);
        av_dict_set(opts, "delay", "0", 0);
        /* AV1 exposes cbr only as an rc value, not as a boolean option. */
        av_dict_set(opts, "rc", "cbr", 0);
        if (cfg->chroma_444 && spec->codec == XDESK_CODEC_H264) {
            av_dict_set(opts, "profile", "high444p", 0);
        } else if (cfg->chroma_444 && spec->codec == XDESK_CODEC_HEVC) {
            av_dict_set(opts, "profile", "rext", 0);
        } else if (cfg->hdr10 && spec->codec == XDESK_CODEC_HEVC) {
            av_dict_set(opts, "profile", "main10", 0);
        }
        if (cfg->intra_refresh && spec->intra_refresh) {
            av_dict_set(opts, "intra-refresh", "1", 0);
        }
        break;

    case XDESK_BACKEND_AMF:
        av_dict_set(opts, "usage", "ultralowlatency", 0);
        av_dict_set(opts, "quality", "speed", 0);
        av_dict_set(opts, "rc", "cbr", 0);
        av_dict_set(opts, "preanalysis", "0", 0);
        if (cfg->hdr10 && spec->codec == XDESK_CODEC_HEVC) {
            av_dict_set(opts, "profile", "main10", 0);
        }
        if (cfg->intra_refresh && spec->intra_refresh) {
            av_dict_set(opts, "intra_refresh_mb", "16", 0);
        }
        break;

    case XDESK_BACKEND_QSV:
        av_dict_set(opts, "preset", "veryfast", 0);
        av_dict_set(opts, "async_depth", "1", 0);
        av_dict_set(opts, "low_delay_brc", "1", 0);
        if (cfg->hdr10 && spec->codec == XDESK_CODEC_HEVC) {
            av_dict_set(opts, "profile", "main10", 0);
        }
        if (cfg->intra_refresh && spec->intra_refresh) {
            av_dict_set(opts, "int_ref_type", "vertical", 0);
            av_dict_set(opts, "int_ref_cycle_size", "8", 0);
        }
        break;

    case XDESK_BACKEND_VAAPI:
        av_dict_set(opts, "rc_mode", "CBR", 0);
        av_dict_set(opts, "async_depth", "1", 0);
        if (cfg->hdr10 && spec->codec == XDESK_CODEC_HEVC) {
            av_dict_set(opts, "profile", "main10", 0);
        }
        if (cfg->intra_refresh && spec->intra_refresh) {
            av_dict_set(opts, "intra_refresh_mode", "1", 0);
        }
        break;

    case XDESK_BACKEND_OPENH264:
        av_dict_set(opts, "profile", "constrained_baseline", 0);
        av_dict_set(opts, "rc_mode", "bitrate", 0);
        av_dict_set(opts, "allow_skip_frames", "1", 0);
        break;

    default:
        break;
    }
}

/* One frame, rounded up. Keep a 64 kbit floor at low target rates. */
static int vbv_bits(int64_t bps, int fps) {
    int64_t bits = (bps + fps - 1) / fps;
    if (bits > INT_MAX) return 0;
    return bits < 64000 ? 64000 : (int)bits;
}

static void mark_frame_keyframe(AVFrame *frame, int force_keyframe) {
    if (force_keyframe) {
        frame->pict_type = AV_PICTURE_TYPE_I;
#if LIBAVUTIL_VERSION_MAJOR >= 58
        frame->flags |= AV_FRAME_FLAG_KEY;
#else
        frame->key_frame = 1;
#endif
    } else {
        frame->pict_type = AV_PICTURE_TYPE_NONE;
#if LIBAVUTIL_VERSION_MAJOR >= 58
        frame->flags &= ~AV_FRAME_FLAG_KEY;
#else
        frame->key_frame = 0;
#endif
    }
}

static int ensure_out_buf(XDeskEncContext *ctx, size_t needed) {
    if (needed <= ctx->out_cap) {
        return XDESK_OK;
    }
    size_t new_cap = ctx->out_cap ? ctx->out_cap : 65536;
    while (new_cap < needed) {
        if (new_cap > (SIZE_MAX / 2)) {
            return XDESK_ERR_NOMEM;
        }
        new_cap *= 2;
    }
    uint8_t *buf = (uint8_t *)realloc(ctx->out_buf, new_cap);
    if (buf == NULL) {
        return XDESK_ERR_NOMEM;
    }
    ctx->out_buf = buf;
    ctx->out_cap = new_cap;
    return XDESK_OK;
}

static int drain_encoded_packet(XDeskEncContext *ctx, XDeskEncodedPacket *out_pkt) {
    size_t total = 0;
    int64_t pts = AV_NOPTS_VALUE;
    int is_key = 0;
    *out_pkt = (XDeskEncodedPacket){0};

    for (;;) {
        av_packet_unref(ctx->pkt);
        int ret = avcodec_receive_packet(ctx->avctx, ctx->pkt);
        if (ret == AVERROR(EAGAIN) || ret == AVERROR_EOF) {
            break;
        }
        if (ret < 0) {
            return XDESK_ERR_ENCODE_FAILED;
        }
        if (ctx->pkt->size <= 0) continue;
        if (total == 0) pts = ctx->pkt->pts;
        size_t size = (size_t)ctx->pkt->size;
        if (size > SIZE_MAX - total || ensure_out_buf(ctx, total + size) != XDESK_OK) {
            av_packet_unref(ctx->pkt);
            return XDESK_ERR_NOMEM;
        }
        memcpy(ctx->out_buf + total, ctx->pkt->data, size);
        total += size;
        if ((ctx->pkt->flags & AV_PKT_FLAG_KEY) != 0) {
            is_key = 1;
        }
    }

    if (!total) {
        return XDESK_ERR_AGAIN;
    }

    ctx->produced_packet = 1;
    out_pkt->data        = ctx->out_buf;
    out_pkt->size        = total;
    out_pkt->pts         = pts;
    out_pkt->is_keyframe = is_key;
    out_pkt->hdr10       = ctx->cfg.hdr10 ? 1 : 0;
    return XDESK_OK;
}

XDESK_MEDIA_API int xdesk_media_abi_version(void) {
    return XDESK_MEDIA_ABI_VERSION;
}

XDESK_MEDIA_API int xdesk_enc_probe(XDeskEncCandidate *out, int max_count) {
    if (!xdesk_libav_allowed()) return 0;
    int count = 0;
    for (size_t i = 0; i < kEncoderCatalogCount; ++i) {
        const XDeskEncoderSpec *spec = &kEncoderCatalog[i];
        if (!backend_supported_on_platform(spec->backend)) {
            continue;
        }
        if (avcodec_find_encoder_by_name(spec->name) == NULL) {
            continue;
        }
        if (out && max_count > 0) {
            if (count == max_count) break;
            out[count] = candidate(spec);
        }
        count++;
    }
    return count;
}

/* For X11 system memory capture only. A supplied pool bypasses this upload. */
static AVBufferRef *vaapi_upload_pool(int width, int height) {
    AVBufferRef *device = NULL;
    if (av_hwdevice_ctx_create(&device, AV_HWDEVICE_TYPE_VAAPI, NULL, NULL, 0) < 0)
        return NULL;
    AVBufferRef *pool = av_hwframe_ctx_alloc(device);
    av_buffer_unref(&device);
    if (!pool) return NULL;
    AVHWFramesContext *hw = (AVHWFramesContext *)pool->data;
    hw->format = AV_PIX_FMT_VAAPI;
    hw->sw_format = AV_PIX_FMT_NV12;
    hw->width = width;
    hw->height = height;
    if (av_hwframe_ctx_init(pool) < 0) av_buffer_unref(&pool);
    return pool;
}

XDESK_MEDIA_API XDeskEncContext *xdesk_enc_open(const XDeskEncConfig *cfg) {
    if (!xdesk_libav_allowed() || cfg == NULL || cfg->width <= 0 || cfg->height <= 0 ||
        cfg->fps <= 0 || cfg->fps > INT_MAX / 2 || cfg->bitrate_kbps <= 0 ||
        (cfg->hdr10 && cfg->chroma_444)) {
        return NULL;
    }
    const int64_t bps = (int64_t)cfg->bitrate_kbps * 1000;
    const int buffer_bits = vbv_bits(bps, cfg->fps);
    if (!buffer_bits) return NULL;

    for (size_t i = 0; i < kEncoderCatalogCount; ++i) {
        const XDeskEncoderSpec *spec = &kEncoderCatalog[i];
        if (!spec_matches_config(spec, cfg)) {
            continue;
        }

        const AVCodec *codec = avcodec_find_encoder_by_name(spec->name);
        if (codec == NULL) {
            continue;
        }

        enum AVPixelFormat pix_fmt = choose_pixel_format(spec, cfg);
        if (pix_fmt == AV_PIX_FMT_NONE) continue;
        AVCodecContext *avctx = avcodec_alloc_context3(codec);
        if (avctx == NULL) {
            continue;
        }

        avctx->width        = cfg->width;
        avctx->height       = cfg->height;
        avctx->pix_fmt      = pix_fmt;
        avctx->time_base    = (AVRational){ 1, cfg->fps };
        avctx->framerate    = (AVRational){ cfg->fps, 1 };
        avctx->gop_size     = (cfg->gop_frames > 0) ? cfg->gop_frames : (cfg->fps * 2);
        avctx->max_b_frames = 0;
        avctx->flags       |= AV_CODEC_FLAG_LOW_DELAY;

        avctx->bit_rate = bps;
        avctx->rc_max_rate = bps;
        avctx->rc_buffer_size = buffer_bits;

        if (cfg->hdr10) {
            avctx->color_primaries = AVCOL_PRI_BT2020;
            avctx->color_trc       = AVCOL_TRC_SMPTE2084;
            avctx->colorspace      = AVCOL_SPC_BT2020_NCL;
            avctx->color_range     = AVCOL_RANGE_MPEG;
        } else {
            avctx->color_primaries = AVCOL_PRI_BT709;
            avctx->color_trc       = AVCOL_TRC_IEC61966_2_1;
            avctx->colorspace      = AVCOL_SPC_BT709;
            avctx->color_range     = AVCOL_RANGE_MPEG;
        }

        if (cfg->hw_frames_ctx || pix_fmt == AV_PIX_FMT_VAAPI) {
            avctx->hw_frames_ctx = cfg->hw_frames_ctx
                ? av_buffer_ref((AVBufferRef *)cfg->hw_frames_ctx)
                : vaapi_upload_pool(cfg->width, cfg->height);
            if (avctx->hw_frames_ctx == NULL) {
                avcodec_free_context(&avctx);
                continue;
            }
        }

        AVDictionary *opts = NULL;
        apply_backend_options(spec, cfg, &opts);

        int ret = avcodec_open2(avctx, codec, &opts);
        int rejected = ret < 0;
        if (ret < 0) {
            char reason[AV_ERROR_MAX_STRING_SIZE] = {0};
            av_strerror(ret, reason, sizeof(reason));
            av_log(avctx, AV_LOG_WARNING, "XDesk: %s open failed (%d): %s\n", spec->name, ret, reason);
        } else {
            const AVDictionaryEntry *entry = NULL;
            while ((entry = av_dict_get(opts, "", entry, AV_DICT_IGNORE_SUFFIX))) {
                av_log(avctx, AV_LOG_WARNING, "XDesk: %s rejected unused option '%s'\n",
                       spec->name, entry->key);
                rejected = 1;
            }
            if (avctx->pix_fmt != pix_fmt || avctx->width != cfg->width || avctx->height != cfg->height) {
                av_log(avctx, AV_LOG_WARNING,
                       "XDesk: %s requested %dx%d format %d, got %dx%d format %d\n",
                       spec->name, cfg->width, cfg->height, pix_fmt,
                       avctx->width, avctx->height, avctx->pix_fmt);
                rejected = 1;
            }
        }
        av_dict_free(&opts);
        if (rejected) {
            avcodec_free_context(&avctx);
            continue;
        }

        XDeskEncContext *ctx = (XDeskEncContext *)calloc(1, sizeof(XDeskEncContext));
        if (ctx == NULL) {
            avcodec_free_context(&avctx);
            return NULL;
        }

        ctx->avctx         = avctx;
        ctx->cfg           = *cfg;
        /* The caller can drop its AVBufferRef as soon as open returns. */
        if (cfg->hw_frames_ctx) ctx->cfg.hw_frames_ctx = avctx->hw_frames_ctx;
        ctx->input_pix_fmt = pix_fmt;
        ctx->caps = (XDeskEncCaps){
            .encoder = candidate(spec), .width = cfg->width, .height = cfg->height,
            .fps = cfg->fps, .chroma_444 = !!cfg->chroma_444, .hdr10 = !!cfg->hdr10,
            .vbv_bits = buffer_bits
        };

        ctx->pkt = av_packet_alloc();
        ctx->frame = av_frame_alloc();
        if (ctx->pkt == NULL || ctx->frame == NULL) {
            xdesk_enc_close(ctx);
            return NULL;
        }

        if (!avctx->hw_frames_ctx) {
            ctx->frame->format = pix_fmt;
            ctx->frame->width  = cfg->width;
            ctx->frame->height = cfg->height;
            if (av_frame_get_buffer(ctx->frame, 32) < 0) {
                xdesk_enc_close(ctx);
                return NULL;
            }
        }

        return ctx;
    }

    return NULL;
}

XDESK_MEDIA_API int xdesk_enc_get_caps(const XDeskEncContext *ctx, XDeskEncCaps *out) {
    if (ctx == NULL || out == NULL) {
        return XDESK_ERR_INVALID_ARG;
    }
    if (!ctx->produced_packet) {
        *out = (XDeskEncCaps){0};
        return XDESK_ERR_AGAIN;
    }
    *out = ctx->caps;
    return XDESK_OK;
}

static int submit_frame(XDeskEncContext *ctx, int64_t pts, XDeskEncodedPacket *out_pkt) {
    ctx->frame->pts = pts;
    // A fresh hardware frame may not inherit the encoder's color description.
    ctx->frame->color_primaries = ctx->avctx->color_primaries;
    ctx->frame->color_trc = ctx->avctx->color_trc;
    ctx->frame->colorspace = ctx->avctx->colorspace;
    ctx->frame->color_range = ctx->avctx->color_range;
    mark_frame_keyframe(ctx->frame, atomic_take_flag(&ctx->force_keyframe) != 0);
    int ret = avcodec_send_frame(ctx->avctx, ctx->frame);
    if (ret < 0) {
        return ret == AVERROR(EAGAIN) ? XDESK_ERR_AGAIN : XDESK_ERR_ENCODE_FAILED;
    }
    return drain_encoded_packet(ctx, out_pkt);
}

#if defined(_WIN32)
XDESK_MEDIA_API XDeskEncContext *xdesk_d3d11_open(const XDeskEncConfig *cfg, void *device) {
    if (!device || !cfg || cfg->hw_frames_ctx || cfg->chroma_444 ||
        cfg->width <= 0 || cfg->height <= 0 || (cfg->width & 1) || (cfg->height & 1) ||
        !xdesk_libav_allowed()) return NULL;
    AVBufferRef *dev = av_hwdevice_ctx_alloc(AV_HWDEVICE_TYPE_D3D11VA);
    if (!dev) return NULL;
    AVHWDeviceContext *hw = (AVHWDeviceContext *)dev->data;
    AVD3D11VADeviceContext *d3d = (AVD3D11VADeviceContext *)hw->hwctx;
    d3d->device = (ID3D11Device *)device;
    ID3D11Device_AddRef(d3d->device);
    AVBufferRef *pool = NULL;
    if (av_hwdevice_ctx_init(dev) >= 0) pool = av_hwframe_ctx_alloc(dev);
    av_buffer_unref(&dev);
    if (!pool) return NULL;
    AVHWFramesContext *frames = (AVHWFramesContext *)pool->data;
    frames->format = AV_PIX_FMT_D3D11;
    frames->sw_format = cfg->hdr10 ? AV_PIX_FMT_P010LE : AV_PIX_FMT_NV12;
    frames->width = cfg->width;
    frames->height = cfg->height;
    // A dynamic pool gives each outstanding frame a separate texture, slice 0.
    ((AVD3D11VAFramesContext *)frames->hwctx)->BindFlags = D3D11_BIND_RENDER_TARGET;
    XDeskEncContext *ctx = NULL;
    if (av_hwframe_ctx_init(pool) >= 0) {
        XDeskEncConfig input = *cfg;
        if (cfg->prefer_backend == XDESK_BACKEND_QSV) {
            AVBufferRef *qsv = NULL, *derived = NULL;
            if (av_hwdevice_ctx_create_derived(&qsv, AV_HWDEVICE_TYPE_QSV, frames->device_ref, 0) >= 0 &&
                av_hwframe_ctx_create_derived(&derived, AV_PIX_FMT_QSV, qsv, pool,
                                              AV_HWFRAME_MAP_READ | AV_HWFRAME_MAP_DIRECT) >= 0) {
                input.hw_frames_ctx = derived;
                ctx = xdesk_enc_open(&input);
            }
            av_buffer_unref(&derived);
            av_buffer_unref(&qsv);
        } else {
            input.hw_frames_ctx = pool;
            ctx = xdesk_enc_open(&input);
        }
        if (ctx) {
            ctx->d3d_pool = pool;
            pool = NULL;
        }
    }
    av_buffer_unref(&pool);
    return ctx;
}

XDESK_MEDIA_API int xdesk_d3d11_acquire(XDeskEncContext *ctx, void **texture) {
    if (!texture || !ctx || !ctx->d3d_pool || ctx->frame->buf[0]) return XDESK_ERR_ENCODE_FAILED;
    if (av_hwframe_get_buffer(ctx->d3d_pool, ctx->frame, 0) < 0) return XDESK_ERR_ENCODE_FAILED;
    if (ctx->frame->data[1] || !ctx->frame->data[0]) {
        av_frame_unref(ctx->frame);
        return XDESK_ERR_ENCODE_FAILED;
    }
    *texture = ctx->frame->data[0];
    return XDESK_OK;
}

XDESK_MEDIA_API int xdesk_d3d11_submit(XDeskEncContext *ctx, int64_t pts, XDeskEncodedPacket *out) {
    if (!ctx || !out || !ctx->d3d_pool || !ctx->frame->buf[0])
        return XDESK_ERR_INVALID_ARG;
    if (ctx->input_pix_fmt == AV_PIX_FMT_QSV) {
        AVFrame *mapped = av_frame_alloc();
        if (mapped) {
            mapped->format = AV_PIX_FMT_QSV;
            mapped->hw_frames_ctx = av_buffer_ref(ctx->avctx->hw_frames_ctx);
        }
        if (!mapped || !mapped->hw_frames_ctx ||
            av_hwframe_map(mapped, ctx->frame, AV_HWFRAME_MAP_READ | AV_HWFRAME_MAP_DIRECT) < 0) {
            av_frame_free(&mapped);
            av_frame_unref(ctx->frame);
            return XDESK_ERR_ENCODE_FAILED;
        }
        av_frame_unref(ctx->frame);
        av_frame_move_ref(ctx->frame, mapped);
        av_frame_free(&mapped);
    }
    int rc = submit_frame(ctx, pts, out);
    av_frame_unref(ctx->frame);
    return rc;
}
#endif

XDESK_MEDIA_API int xdesk_enc_encode_nv12(
    XDeskEncContext    *ctx,
    const uint8_t      *y_plane,
    int                 y_stride,
    const uint8_t      *uv_plane,
    int                 uv_stride,
    int64_t             pts,
    XDeskEncodedPacket *out_pkt
) {
    if (ctx == NULL || y_plane == NULL || uv_plane == NULL || out_pkt == NULL) {
        return XDESK_ERR_INVALID_ARG;
    }
    if (ctx->input_pix_fmt == AV_PIX_FMT_VAAPI && !ctx->cfg.hw_frames_ctx) {
        int w = ctx->cfg.width, h = ctx->cfg.height;
        if ((w & 1) || (h & 1) || y_stride < w || uv_stride < w)
            return XDESK_ERR_INVALID_ARG;
        AVFrame src = { .format = AV_PIX_FMT_NV12, .width = w, .height = h,
            .data = { (uint8_t *)y_plane, (uint8_t *)uv_plane },
            .linesize = { y_stride, uv_stride } };
        src.extended_data = src.data;
        int rc = XDESK_ERR_ENCODE_FAILED;
        if (av_hwframe_get_buffer(ctx->avctx->hw_frames_ctx, ctx->frame, 0) >= 0 &&
            av_hwframe_transfer_data(ctx->frame, &src, 0) >= 0)
            rc = submit_frame(ctx, pts, out_pkt);
        av_frame_unref(ctx->frame);
        return rc;
    }
    if (ctx->avctx->hw_frames_ctx || (ctx->input_pix_fmt != AV_PIX_FMT_NV12 && ctx->input_pix_fmt != AV_PIX_FMT_YUV420P)) {
        return XDESK_ERR_UNSUPPORTED;
    }

    if (av_frame_make_writable(ctx->frame) < 0) {
        return XDESK_ERR_ENCODE_FAILED;
    }

    const int w = ctx->cfg.width;
    const int h = ctx->cfg.height;
    const int chroma_w = (w + 1) / 2;
    const int chroma_h = (h + 1) / 2;

    if (y_stride < w || uv_stride < chroma_w * 2) {
        return XDESK_ERR_INVALID_ARG;
    }

    /* Copy luma plane */
    for (int y = 0; y < h; ++y) {
        memcpy(
            ctx->frame->data[0] + (size_t)y * (size_t)ctx->frame->linesize[0],
            y_plane + (size_t)y * (size_t)y_stride,
            (size_t)w
        );
    }

    if (ctx->input_pix_fmt == AV_PIX_FMT_NV12) {
        /* Copy interleaved UV plane directly */
        for (int y = 0; y < chroma_h; ++y) {
            memcpy(
                ctx->frame->data[1] + (size_t)y * (size_t)ctx->frame->linesize[1],
                uv_plane + (size_t)y * (size_t)uv_stride,
                (size_t)chroma_w * 2
            );
        }
    } else {
        /* Deinterleave NV12 UV -> YUV420P U and V planes (e.g. for libopenh264) */
        for (int y = 0; y < chroma_h; ++y) {
            const uint8_t *src = uv_plane + (size_t)y * (size_t)uv_stride;
            uint8_t *dst_u = ctx->frame->data[1] + (size_t)y * (size_t)ctx->frame->linesize[1];
            uint8_t *dst_v = ctx->frame->data[2] + (size_t)y * (size_t)ctx->frame->linesize[2];
            for (int x = 0; x < chroma_w; ++x) {
                dst_u[x] = src[x * 2];
                dst_v[x] = src[x * 2 + 1];
            }
        }
    }

    return submit_frame(ctx, pts, out_pkt);
}

XDESK_MEDIA_API int xdesk_enc_encode_hwframe(
    XDeskEncContext      *ctx,
    const AVFrame        *frame,
    int64_t               pts,
    XDeskEncodedPacket   *out_pkt
) {
    if (!ctx || !frame || !out_pkt) return XDESK_ERR_INVALID_ARG;
    if (!ctx->avctx->hw_frames_ctx || ctx->d3d_pool) return XDESK_ERR_UNSUPPORTED;
    if (!frame->buf[0] || !frame->hw_frames_ctx ||
        frame->hw_frames_ctx->data != ctx->avctx->hw_frames_ctx->data ||
        frame->format != ctx->input_pix_fmt ||
        frame->width != ctx->cfg.width || frame->height != ctx->cfg.height)
        return XDESK_ERR_INVALID_ARG;

    if (av_frame_ref(ctx->frame, frame) < 0) return XDESK_ERR_NOMEM;
    int status = submit_frame(ctx, pts, out_pkt);
    av_frame_unref(ctx->frame);
    return status;
}

XDESK_MEDIA_API int xdesk_enc_set_bitrate(XDeskEncContext *ctx, int32_t kbps) {
    if (ctx == NULL || ctx->avctx == NULL || kbps <= 0) {
        return XDESK_ERR_INVALID_ARG;
    }
    if (kbps == ctx->cfg.bitrate_kbps) return XDESK_OK;
    if (!vbv_bits((int64_t)kbps * 1000, ctx->cfg.fps))
        return XDESK_ERR_INVALID_ARG;

    /* Reopen alongside the running encoder. Do not claim that updating an
     * AVCodecContext field acknowledges a rate change on every driver.
     * Hooks can own backend-specific resources; leave those sessions alone. */
    if (ctx->invalidate_hook || (ctx->avctx->hw_frames_ctx && ctx->frame->buf[0]))
        return XDESK_ERR_UNSUPPORTED;
    XDeskEncConfig next_cfg = ctx->cfg;
    next_cfg.prefer_backend = ctx->caps.encoder.backend;
    next_cfg.bitrate_kbps = kbps;
    XDeskEncContext *next = xdesk_enc_open(&next_cfg);
    if (!next) return XDESK_ERR_OPEN_FAILED;

    /* The old output buffer must remain valid until the next encode.
     * Keep the public handle and its atomic keyframe flag stable. */
    avcodec_free_context(&ctx->avctx);
    av_frame_free(&ctx->frame);
    av_packet_free(&ctx->pkt);
    ctx->avctx = next->avctx;
    ctx->frame = next->frame;
    ctx->pkt = next->pkt;
    ctx->cfg = next->cfg;
    ctx->caps = next->caps;
    ctx->input_pix_fmt = next->input_pix_fmt;
    ctx->produced_packet = 0;
    free(next);
    atomic_set_flag(&ctx->force_keyframe, 1);
    return XDESK_OK;
}

XDESK_MEDIA_API int xdesk_enc_request_keyframe(XDeskEncContext *ctx) {
    if (ctx == NULL) {
        return XDESK_ERR_INVALID_ARG;
    }
    atomic_set_flag(&ctx->force_keyframe, 1);
    return XDESK_OK;
}

XDESK_MEDIA_API int xdesk_enc_set_invalidate_ref_hook(
    XDeskEncContext       *ctx,
    XDeskInvalidateRefHook hook,
    void                  *user_data
) {
    if (ctx == NULL) {
        return XDESK_ERR_INVALID_ARG;
    }
    ctx->invalidate_hook      = hook;
    ctx->invalidate_user_data = user_data;
    return XDESK_OK;
}

XDESK_MEDIA_API int xdesk_enc_invalidate_ref(XDeskEncContext *ctx, uint64_t frame_id) {
    if (ctx == NULL) {
        return XDESK_ERR_INVALID_ARG;
    }
    if (ctx->invalidate_hook != NULL) {
        return ctx->invalidate_hook(ctx->invalidate_user_data, frame_id);
    }
    return XDESK_ERR_UNSUPPORTED;
}

XDESK_MEDIA_API void xdesk_enc_close(XDeskEncContext *ctx) {
    if (ctx == NULL) {
        return;
    }
    avcodec_free_context(&ctx->avctx);
    av_frame_free(&ctx->frame);
    av_packet_free(&ctx->pkt);
    av_buffer_unref(&ctx->d3d_pool);
    free(ctx->out_buf);
    free(ctx);
}
