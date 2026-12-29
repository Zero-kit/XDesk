//go:build linux && !android && cgo

#if defined(__linux__) && !defined(__ANDROID__)

#include "ui_linux_internal.h"

#include <libavcodec/avcodec.h>
#include <libavutil/hwcontext.h>
#include <libavutil/imgutils.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static int ensure_plane_buf(uint8_t **buf, size_t *cap, size_t need) {
    if (*cap < need) {
        uint8_t *p = (uint8_t *)realloc(*buf, need);
        if (p) {
            *buf = p;
            *cap = need;
        }
    }
    return *buf != NULL && *cap >= need;
}

static inline uint8_t clamp_u8(int v) {
    if (v < 0) return 0;
    if (v > 255) return 255;
    return (uint8_t)v;
}

static int plane_has_rows(const AVFrame *f, int index, int row_bytes, int rows) {
    if (!f->data[index]) return 0;
    int64_t stride = f->linesize[index];
    if (stride < 0) stride = -stride;
    return stride >= row_bytes && stride * (rows - 1) <= PTRDIFF_MAX - row_bytes;
}

static const uint8_t *frame_row(const AVFrame *f, int index, int row) {
    return f->data[index] + (ptrdiff_t)row * f->linesize[index];
}

static int publish_avframe(AVFrame *f, uint64_t owner) {
    if (owner != atomic_load(&g_state.q_owner)) return 0;
    if (!f || f->width <= 0 || f->height <= 0) return AVERROR_INVALIDDATA;
    int is_nv12 = (f->format == AV_PIX_FMT_NV12);
    int is_yuv420 = (f->format == AV_PIX_FMT_YUV420P || f->format == AV_PIX_FMT_YUVJ420P);
    int is_yuv444 = (f->format == AV_PIX_FMT_YUV444P || f->format == AV_PIX_FMT_YUVJ444P);
    if (!is_nv12 && !is_yuv420 && !is_yuv444) return AVERROR(ENOSYS);

    int w = f->width;
    int h = f->height;
    if (av_image_check_size((unsigned)w, (unsigned)h, 0, NULL) < 0) return AVERROR_INVALIDDATA;
    int ch_h = (h + 1) / 2;
    int ch_w = (w + 1) / 2;
    int uv_rows = is_yuv444 ? h : ch_h;
    int uv_stride = is_yuv444 ? w : (is_nv12 ? 2 * ch_w : ch_w);
    if (!plane_has_rows(f, 0, w, h) || !plane_has_rows(f, 1, uv_stride, uv_rows) ||
        (!is_nv12 && !plane_has_rows(f, 2, uv_stride, uv_rows))) return AVERROR_INVALIDDATA;

    pthread_mutex_lock(&g_state.mu);
    if (is_yuv444) {
        // Convert full-chroma YUV444P directly to RGBA32 (mode=2) so SDL2 renders crisp 4:4:4 text.
        int allocated = ensure_plane_buf(&g_state.plane_y, &g_state.buf_y_cap, (size_t)w * (size_t)h * 4);
        if (allocated) {
            int full_range = (f->format == AV_PIX_FMT_YUVJ444P || f->color_range == AVCOL_RANGE_JPEG);
            for (int y = 0; y < h; y++) {
                const uint8_t *py = frame_row(f, 0, y);
                const uint8_t *pu = frame_row(f, 1, y);
                const uint8_t *pv = frame_row(f, 2, y);
                uint8_t *dst = g_state.plane_y + (size_t)y * (size_t)w * 4;
                for (int x = 0; x < w; x++) {
                    int Y = full_range ? ((int)py[x] << 8) : (298 * ((int)py[x] - 16));
                    int U = (int)pu[x] - 128;
                    int V = (int)pv[x] - 128;
                    dst[x * 4 + 0] = clamp_u8((Y + 403 * V + 128) >> 8);
                    dst[x * 4 + 1] = clamp_u8((Y - 48 * U - 120 * V + 128) >> 8);
                    dst[x * 4 + 2] = clamp_u8((Y + 475 * U + 128) >> 8);
                    dst[x * 4 + 3] = 255;
                }
            }
            g_state.stride_y = w * 4;
            g_state.stride_u = 0;
            g_state.stride_v = 0;
            g_state.frame_is_nv12 = 2;
            g_state.frame_w = w;
            g_state.frame_h = h;
            g_state.video_w = w;
            g_state.video_h = h;
            g_state.frame_owner = owner;
            g_state.frame_ready = 1;
        }
        pthread_mutex_unlock(&g_state.mu);
        if (allocated) xdesk_linux_wake();
        return allocated ? 0 : AVERROR(ENOMEM);
    }
    const size_t uv_size = (size_t)uv_stride * (size_t)ch_h;
    int allocated = ensure_plane_buf(&g_state.plane_y, &g_state.buf_y_cap, (size_t)w * (size_t)h)
        && ensure_plane_buf(&g_state.plane_u, &g_state.buf_u_cap, uv_size)
        && (is_nv12 || ensure_plane_buf(&g_state.plane_v, &g_state.buf_v_cap, uv_size));
    if (allocated) {
        for (int y = 0; y < h; y++) {
            memcpy(g_state.plane_y + (size_t)y * (size_t)w, frame_row(f, 0, y), (size_t)w);
        }
        if (is_nv12) {
            for (int y = 0; y < ch_h; y++) {
                memcpy(g_state.plane_u + (size_t)y * (size_t)uv_stride, frame_row(f, 1, y), (size_t)uv_stride);
            }
            g_state.stride_y = w;
            g_state.stride_u = uv_stride;
            g_state.stride_v = 0;
        } else {
            for (int y = 0; y < ch_h; y++) {
                memcpy(g_state.plane_u + (size_t)y * (size_t)ch_w, frame_row(f, 1, y), (size_t)ch_w);
                memcpy(g_state.plane_v + (size_t)y * (size_t)ch_w, frame_row(f, 2, y), (size_t)ch_w);
            }
            g_state.stride_y = w;
            g_state.stride_u = ch_w;
            g_state.stride_v = ch_w;
        }
        g_state.frame_is_nv12 = is_nv12;
        g_state.frame_w = w;
        g_state.frame_h = h;
        g_state.video_w = w;
        g_state.video_h = h;
        g_state.frame_owner = owner;
        g_state.frame_ready = 1;
    }
    pthread_mutex_unlock(&g_state.mu);
    if (allocated) xdesk_linux_wake();
    return allocated ? 0 : AVERROR(ENOMEM);
}

static AVCodecContext *new_decoder_context(const AVCodec *codec) {
    AVCodecContext *ctx = avcodec_alloc_context3(codec);
    if (!ctx) return NULL;
    ctx->flags |= AV_CODEC_FLAG_LOW_DELAY;
    ctx->flags2 |= AV_CODEC_FLAG2_FAST;
    ctx->thread_count = 4;
    ctx->thread_type = FF_THREAD_SLICE;
    return ctx;
}

static AVCodecContext *open_decoder(int format, AVBufferRef **hw_dev_out, int software_only) {
    const AVCodec *codec;
    if (format == XD_CODEC_AV1) {
        // Some FFmpeg builds expose a native AV1 decoder that only works
        // with an external hardware context. Probe a real CPU decoder.
        codec = avcodec_find_decoder_by_name("libdav1d");
        if (!codec) codec = avcodec_find_decoder_by_name("libaom-av1");
    } else {
        codec = avcodec_find_decoder(format == XD_CODEC_HEVC ? AV_CODEC_ID_HEVC : AV_CODEC_ID_H264);
    }
    if (!codec) return NULL;
    AVCodecContext *ctx = new_decoder_context(codec);
    if (!ctx) return NULL;

    if (format == XD_CODEC_AV1) {
        AVDictionary *options = NULL;
        av_dict_set(&options, "max_frame_delay", "1", 0);
        av_dict_set(&options, "framethreads", "1", 0);
        const int result = avcodec_open2(ctx, codec, &options);
        av_dict_free(&options);
        if (result < 0) avcodec_free_context(&ctx);
        return ctx;
    }

    // Try VA-API first, then CUDA (NVDEC), falling back to CPU automatically.
    AVBufferRef *hw = NULL;
    if (!software_only && av_hwdevice_ctx_create(&hw, AV_HWDEVICE_TYPE_VAAPI, NULL, NULL, 0) < 0) {
        av_buffer_unref(&hw);
        if (av_hwdevice_ctx_create(&hw, AV_HWDEVICE_TYPE_CUDA, NULL, NULL, 0) < 0) {
            av_buffer_unref(&hw);
        }
    }
    if (hw) {
        ctx->hw_device_ctx = av_buffer_ref(hw);
        if (ctx->hw_device_ctx && avcodec_open2(ctx, codec, NULL) >= 0) {
            *hw_dev_out = hw;
            return ctx;
        }
        avcodec_free_context(&ctx);
        av_buffer_unref(&hw);
        ctx = new_decoder_context(codec);
        if (!ctx) return NULL;
    }
    if (avcodec_open2(ctx, codec, NULL) < 0) avcodec_free_context(&ctx);
    return ctx;
}

int xdesk_linux_supports_av1(void) {
    AVBufferRef *hw = NULL;
    AVCodecContext *ctx = open_decoder(XD_CODEC_AV1, &hw, 1);
    if (!ctx) return 0;
    avcodec_free_context(&ctx);
    return 1;
}

static int drain_decoded_frames(AVCodecContext *ctx, AVFrame *frame, AVFrame *sw_frame, int *failures, uint64_t owner) {
    int rc;
    while ((rc = avcodec_receive_frame(ctx, frame)) == 0) {
        if (frame->hw_frames_ctx != NULL) {
            av_frame_unref(sw_frame);
            rc = av_hwframe_transfer_data(sw_frame, frame, 0);
            if (rc == 0) rc = publish_avframe(sw_frame, owner);
        } else {
            rc = publish_avframe(frame, owner);
        }
        av_frame_unref(frame);
        if (rc < 0) return rc;
        // An accepted packet alone does not prove a frame can be displayed.
        *failures = 0;
    }
    return rc == AVERROR(EAGAIN) ? 0 : rc;
}

enum decode_recovery { RETRY_KEY, RETRY_SOFTWARE, FALLBACK_CODEC, FALLBACK_CHROMA };

static enum decode_recovery decode_failure(int format, int hardware, int error, int failures) {
    // A dropped network packet is recoverable. An unsupported pixel format
    // or a failing decoder after a fresh IDR needs a different pipeline.
    if (format == XD_CODEC_AV1) return FALLBACK_CODEC;
    if (error != AVERROR(ENOSYS) && failures < 2) return RETRY_KEY;
    if (hardware) return RETRY_SOFTWARE;
    return format == XD_CODEC_H264 ? FALLBACK_CHROMA : FALLBACK_CODEC;
}

void *xdesk_linux_decode_worker(void *arg) {
    (void)arg;
    AVCodecContext *ctx = NULL;
    AVBufferRef *hw_dev = NULL;
    AVPacket *pkt = NULL;
    AVFrame *frame = NULL;
    AVFrame *sw_frame = NULL;
    int cur_format = -1;
    uint64_t cur_owner = 0;
    int awaiting_idr = 1, software_only = 0, failures = 0;
    uint32_t last_kf_ms = 0;

    for (;;) {
        pthread_mutex_lock(&g_state.q_mu);
        while (g_state.q_count == 0 && !g_state.q_stop) {
            pthread_cond_wait(&g_state.q_cond, &g_state.q_mu);
        }
        if (g_state.q_stop) {
            pthread_mutex_unlock(&g_state.q_mu);
            break;
        }
        LinuxFrameNode node = g_state.q[g_state.q_head];
        g_state.q[g_state.q_head].data = NULL;
        g_state.q_head = (g_state.q_head + 1) % LINUX_FRAME_Q_CAP;
        g_state.q_count--;
        pthread_mutex_unlock(&g_state.q_mu);

        if (!node.data || node.len <= 0) {
            free(node.data);
            continue;
        }

        if (!pkt) {
            pkt = av_packet_alloc();
            frame = av_frame_alloc();
            sw_frame = av_frame_alloc();
            if (!pkt || !frame || !sw_frame) {
                fprintf(stderr, "[viewer/linux] could not allocate FFmpeg decode buffers\n");
                pthread_mutex_lock(&g_state.q_mu);
                g_state.q_stop = 1;
                pthread_mutex_unlock(&g_state.q_mu);
                xdeskLinuxOnDecoderUnavailable(node.owner, node.format == XD_CODEC_H264);
                free(node.data);
                break;
            }
        }

        if (cur_owner != node.owner || cur_format != node.format) {
            // A decoder may still hold delayed output on a same-codec handover.
            cur_owner = node.owner;
            last_kf_ms = SDL_GetTicks() - 350;
            avcodec_free_context(&ctx);
            av_buffer_unref(&hw_dev);
            cur_format = node.format;
            software_only = failures = 0;
            awaiting_idr = 1;
        }

        if (awaiting_idr) {
            int key = node.keyframe;
            if (!key) {
                uint32_t now = SDL_GetTicks();
                if (now - last_kf_ms >= 350) {
                    last_kf_ms = now;
                    xdeskLinuxOnRequestKeyframe(node.owner);
                }
                free(node.data);
                continue;
            }
            awaiting_idr = 0;
        }

        if (!ctx) ctx = open_decoder(node.format, &hw_dev, software_only);
        if (!ctx) {
            xdeskLinuxOnDecoderUnavailable(node.owner, node.format == XD_CODEC_H264);
            awaiting_idr = 1;
            free(node.data);
            continue;
        }
        av_packet_unref(pkt);
        pkt->data = node.data;
        pkt->size = node.len;

        int send_rc = avcodec_send_packet(ctx, pkt);
        if (send_rc == AVERROR(EAGAIN)) {
            send_rc = drain_decoded_frames(ctx, frame, sw_frame, &failures, node.owner);
            if (send_rc == 0) send_rc = avcodec_send_packet(ctx, pkt);
        }
        if (send_rc == 0) send_rc = drain_decoded_frames(ctx, frame, sw_frame, &failures, node.owner);
        if (send_rc < 0) {
            awaiting_idr = 1;
            enum decode_recovery recovery = decode_failure(node.format, hw_dev != NULL, send_rc, ++failures);
            if (recovery == RETRY_SOFTWARE) {
                avcodec_free_context(&ctx);
                av_buffer_unref(&hw_dev);
                software_only = 1;
                failures = 0;
            } else if (recovery == FALLBACK_CODEC || recovery == FALLBACK_CHROMA) {
                xdeskLinuxOnDecoderUnavailable(node.owner, recovery == FALLBACK_CHROMA);
            }
            uint32_t now = SDL_GetTicks();
            if (now - last_kf_ms >= 350) {
                last_kf_ms = now;
                xdeskLinuxOnRequestKeyframe(node.owner);
            }
        }
        free(node.data);
    }

    if (ctx) avcodec_free_context(&ctx);
    if (hw_dev) av_buffer_unref(&hw_dev);
    av_packet_free(&pkt);
    av_frame_free(&frame);
    av_frame_free(&sw_frame);
    return NULL;
}

int xdesk_linux_enqueue_frame(const uint8_t *data, int len, int format, int keyframe, uint64_t owner) {
    if (!data || len <= 0) return 0;
    // Allocate AV_INPUT_BUFFER_PADDING_SIZE zeroed tail bytes as required by FFmpeg bitstream readers.
    uint8_t *cp = (uint8_t *)malloc((size_t)len + AV_INPUT_BUFFER_PADDING_SIZE);
    if (!cp) return 0;
    memcpy(cp, data, (size_t)len);
    memset(cp + len, 0, AV_INPUT_BUFFER_PADDING_SIZE);

    pthread_mutex_lock(&g_state.q_mu);
    uint64_t previous = atomic_load(&g_state.q_owner);
    if (g_state.q_stop || !owner || owner < previous) {
        pthread_mutex_unlock(&g_state.q_mu);
        free(cp);
        return 0;
    }
    int dropped = 0;
    int refresh = g_state.q_wait_key || g_state.q_count == LINUX_FRAME_Q_CAP;
    if (owner == previous && refresh) {
        // Losing a delta invalidates subsequent deltas, not the prefix the
        // decoder still has. It may contain the only usable initial IDR.
        if (!keyframe) {
            g_state.q_wait_key = 1;
            pthread_mutex_unlock(&g_state.q_mu);
            free(cp);
            return -1;
        }
        dropped = g_state.q_count;
    }
    if (owner != previous || refresh) {
        atomic_store(&g_state.q_owner, owner);
        // Preserve the new route's first IDR even if the previous queue
        // was full. A worker may still hold one old node outside this lock.
        for (int i = 0; i < LINUX_FRAME_Q_CAP; ++i) {
            free(g_state.q[i].data);
            g_state.q[i].data = NULL;
        }
        g_state.q_head = g_state.q_tail = g_state.q_count = g_state.q_wait_key = 0;
    }
    g_state.q[g_state.q_tail].data = cp;
    g_state.q[g_state.q_tail].len = len;
    g_state.q[g_state.q_tail].format = format;
    g_state.q[g_state.q_tail].keyframe = keyframe;
    g_state.q[g_state.q_tail].owner = owner;
    g_state.q_tail = (g_state.q_tail + 1) % LINUX_FRAME_Q_CAP;
    g_state.q_count++;
    pthread_cond_signal(&g_state.q_cond);
    pthread_mutex_unlock(&g_state.q_mu);
    return dropped;
}

#endif
