// Linux portal capture. All raw pixel data stays in DMA-BUF or VA surfaces.
#define _GNU_SOURCE
#include "xdesk_wayland.h"
#include "xdesk_media_policy.h"
#include "wayland_dmabuf.h"
#include <fcntl.h>
#include <unistd.h>
#include <libavutil/hwcontext.h>
#include <libavutil/hwcontext_vaapi.h>

struct XDeskWayland {
    struct pw_thread_loop *loop;
    struct pw_context *context;
    struct pw_core *core;
    struct pw_stream *stream;
    struct spa_hook listener;
    bool pw_initialized, started, failed, active, can_repeat;
    struct spa_video_info_raw format;
    struct pw_buffer *pending;

    // Only the encoding thread accesses the following fields.
    XDeskEncConfig cfg;
    AVBufferRef *device, *pool;
    AVFrame *last;
    int64_t last_pts;
    VADisplay display;
    VAConfigID config;
    VAContextID vpp;
    XDeskEncContext *encoder;
};

static int init_video(XDeskWayland *s, int w, int h) {
    s->pool = av_hwframe_ctx_alloc(s->device);
    if (!s->pool) return 0;
    AVHWFramesContext *hw = (AVHWFramesContext *)s->pool->data;
    hw->format = AV_PIX_FMT_VAAPI;
    hw->sw_format = AV_PIX_FMT_NV12;
    hw->width = w;
    hw->height = h;
    if (av_hwframe_ctx_init(s->pool) < 0) return 0;
    if (vaCreateConfig(s->display, VAProfileNone, VAEntrypointVideoProc,
                       NULL, 0, &s->config) != VA_STATUS_SUCCESS ||
        vaCreateContext(s->display, s->config, w, h, VA_PROGRESSIVE,
                        NULL, 0, &s->vpp) != VA_STATUS_SUCCESS) return 0;
    s->cfg.width = w;
    s->cfg.height = h;
    s->cfg.hw_frames_ctx = s->pool;
    s->cfg.prefer_backend = XDESK_BACKEND_VAAPI;
    s->encoder = xdesk_enc_open(&s->cfg);
    return s->encoder != NULL;
}

// Synchronous completion protects the compositor's buffer. Retain only the
// converted NV12 surface for idle refresh, re-encoding and bitrate changes.
static int convert(XDeskWayland *s, VADRMPRIMESurfaceDescriptor *desc) {
    VASurfaceAttrib attrs[] = {
        { VASurfaceAttribMemoryType, VA_SURFACE_ATTRIB_SETTABLE,
          { VAGenericValueTypeInteger, { .i = VA_SURFACE_ATTRIB_MEM_TYPE_DRM_PRIME_2 } } },
        { VASurfaceAttribExternalBufferDescriptor, VA_SURFACE_ATTRIB_SETTABLE,
          { VAGenericValueTypePointer, { .p = desc } } },
        { VASurfaceAttribPixelFormat, VA_SURFACE_ATTRIB_SETTABLE,
          { VAGenericValueTypeInteger, { .i = (int)desc->fourcc } } }
    };
    VASurfaceID input = VA_INVALID_ID;
    VABufferID params = VA_INVALID_ID;
    AVFrame *dst = av_frame_alloc();
    int ok = 0;
    if (!dst || av_hwframe_get_buffer(s->pool, dst, 0) < 0) goto end;
    VASurfaceID output = (VASurfaceID)(uintptr_t)dst->data[3];
    if (vaCreateSurfaces(s->display, VA_RT_FORMAT_RGB32, desc->width, desc->height,
                         &input, 1, attrs, SPA_N_ELEMENTS(attrs)) != VA_STATUS_SUCCESS) goto end;
    VAProcPipelineParameterBuffer vpp = {
        .surface = input,
        .surface_color_standard = VAProcColorStandardSRGB,
        .output_color_standard = VAProcColorStandardBT709,
        .input_color_properties.color_range = VA_SOURCE_RANGE_FULL,
        .output_color_properties.color_range = VA_SOURCE_RANGE_REDUCED
    };
    if (vaCreateBuffer(s->display, s->vpp, VAProcPipelineParameterBufferType,
                       sizeof(vpp), 1, &vpp, &params) != VA_STATUS_SUCCESS ||
        vaBeginPicture(s->display, s->vpp, output) != VA_STATUS_SUCCESS) goto end;
    VAStatus rendered = vaRenderPicture(s->display, s->vpp, &params, 1);
    VAStatus submitted = vaEndPicture(s->display, s->vpp);
    VAStatus synced = vaSyncSurface(s->display, output);
    if (rendered == VA_STATUS_SUCCESS && submitted == VA_STATUS_SUCCESS && synced == VA_STATUS_SUCCESS) {
        av_frame_free(&s->last);
        s->last = dst;
        dst = NULL;
        ok = 1;
    }
end:
    if (params != VA_INVALID_ID) vaDestroyBuffer(s->display, params);
    if (input != VA_INVALID_ID) vaDestroySurfaces(s->display, &input, 1);
    av_frame_free(&dst);
    return ok;
}

static void recycle(XDeskWayland *s) {
    if (s->pending && pw_stream_queue_buffer(s->stream, s->pending) < 0) s->failed = true;
    s->pending = NULL;
}

// No RT callback. Loop callbacks and the consumer serialize through the loop
// lock. A slow encoder never builds a backlog of compositor-owned buffers.
static void process(void *userdata) {
    XDeskWayland *s = userdata;
    struct pw_buffer *buf;
    while ((buf = pw_stream_dequeue_buffer(s->stream))) {
        struct spa_meta_header *header = spa_buffer_find_meta_data(buf->buffer, SPA_META_Header, sizeof(*header));
        if (header && (header->flags & (SPA_META_HEADER_FLAG_CORRUPTED | SPA_META_HEADER_FLAG_GAP))) {
            if (pw_stream_queue_buffer(s->stream, buf) < 0) s->failed = true;
            continue;
        }
        recycle(s);
        s->pending = buf;
    }
}

static void removed(void *userdata, struct pw_buffer *buf) {
    XDeskWayland *s = userdata;
    if (s->pending == buf) s->pending = NULL;
}

static void state_changed(void *userdata, enum pw_stream_state old, enum pw_stream_state state, const char *error) {
    (void)old; (void)error;
    XDeskWayland *s = userdata;
    s->active = state == PW_STREAM_STATE_STREAMING;
    if (state == PW_STREAM_STATE_ERROR || state == PW_STREAM_STATE_UNCONNECTED) s->failed = true;
    if (!s->active) {
        s->can_repeat = false;
        recycle(s);
    }
}

static void format_changed(void *userdata, uint32_t id, const struct spa_pod *param) {
    if (id != SPA_PARAM_Format) return;
    XDeskWayland *s = userdata;
    recycle(s);
    s->can_repeat = false;
    struct spa_video_info_raw fmt = {0};
    if (!param || spa_format_video_raw_parse(param, &fmt) < 0 || !usable_format(&fmt)) {
        s->failed = true;
        return;
    }
    s->format = fmt;
    uint8_t mem[512];
    struct spa_pod_builder b = SPA_POD_BUILDER_INIT(mem, sizeof(mem));
    const struct spa_pod *buffers = spa_pod_builder_add_object(&b,
        SPA_TYPE_OBJECT_ParamBuffers, SPA_PARAM_Buffers,
        SPA_PARAM_BUFFERS_buffers, SPA_POD_CHOICE_RANGE_Int(4, 2, 16),
        SPA_PARAM_BUFFERS_dataType, SPA_POD_CHOICE_FLAGS_Int(1 << SPA_DATA_DmaBuf));
    if (!buffers || pw_stream_update_params(s->stream, &buffers, 1) < 0) s->failed = true;
}

static const struct pw_stream_events events = {
    PW_VERSION_STREAM_EVENTS,
    .state_changed = state_changed, .param_changed = format_changed,
    .remove_buffer = removed, .process = process
};

XDeskWayland *xdesk_wayland_open(int fd, uint32_t node, const XDeskEncConfig *cfg) {
    if (!cfg || fd < 0 || node == 0 || node == PW_ID_ANY || cfg->fps < 1 || cfg->fps > 144 ||
        cfg->bitrate_kbps <= 0 || cfg->chroma_444 || cfg->hdr10 || cfg->hw_frames_ctx) return NULL;
    if (cfg->codec != XDESK_CODEC_H264 || !xdesk_libav_allowed() ||
        !avcodec_find_encoder_by_name("h264_vaapi")) return NULL;
    XDeskWayland *s = calloc(1, sizeof(*s));
    if (!s) return NULL;
    s->cfg = *cfg;
    s->config = s->vpp = VA_INVALID_ID;
    if (av_hwdevice_ctx_create(&s->device, AV_HWDEVICE_TYPE_VAAPI, NULL, NULL, 0) < 0) goto fail;
    AVHWDeviceContext *device = (AVHWDeviceContext *)s->device->data;
    s->display = ((AVVAAPIDeviceContext *)device->hwctx)->display;

    pw_init(NULL, NULL);
    s->pw_initialized = true;
    s->loop = pw_thread_loop_new("xdesk-video", NULL);
    if (!s->loop) goto fail;
    s->context = pw_context_new(pw_thread_loop_get_loop(s->loop), NULL, 0);
    if (!s->context) goto fail;
    // Never connect to a global PipeWire socket. connect_fd takes ownership.
    int owned = fcntl(fd, F_DUPFD_CLOEXEC, 3);
    if (owned < 0) goto fail;
    s->core = pw_context_connect_fd(s->context, owned, NULL, 0);
    if (!s->core) goto fail;
    struct pw_properties *props = pw_properties_new(PW_KEY_MEDIA_TYPE, "Video",
        PW_KEY_MEDIA_CATEGORY, "Capture", PW_KEY_MEDIA_ROLE, "Screen", NULL);
    if (!props) goto fail;
    s->stream = pw_stream_new(s->core, "XDesk authorized video", props);
    if (!s->stream) goto fail;
    pw_stream_add_listener(s->stream, &s->listener, &events, s);
    uint8_t mem[2048];
    struct spa_pod_builder b = SPA_POD_BUILDER_INIT(mem, sizeof(mem));
    const struct spa_pod *offers[SPA_N_ELEMENTS(layouts)];
    for (size_t i = 0; i < SPA_N_ELEMENTS(layouts); ++i)
        if (!(offers[i] = dma_offer(&b, layouts[i].spa))) goto fail;
    if (pw_stream_connect(s->stream, PW_DIRECTION_INPUT, node,
            PW_STREAM_FLAG_AUTOCONNECT | PW_STREAM_FLAG_NO_CONVERT | PW_STREAM_FLAG_DONT_RECONNECT,
            offers, SPA_N_ELEMENTS(offers)) < 0 || pw_thread_loop_start(s->loop) < 0) goto fail;
    s->started = true;
    return s;
fail:
    xdesk_wayland_close(s);
    return NULL;
}

int xdesk_wayland_next(XDeskWayland *s, int64_t pts, int force, XDeskEncodedPacket *out) {
    if (!s || !out) return XDESK_ERR_INVALID_ARG;
    *out = (XDeskEncodedPacket){0};
    int rc = XDESK_ERR_AGAIN;
    pw_thread_loop_lock(s->loop);
    if (s->failed) rc = XDESK_ERR_OPEN_FAILED;
    else if (s->active && s->pending) {
        struct spa_buffer *buf = s->pending->buffer;
        VADRMPRIMESurfaceDescriptor desc;
        off_t size = -1;
        if (buf->n_datas == 1 && buf->datas && buf->datas->type == SPA_DATA_DmaBuf &&
            buf->datas->fd >= 0 && buf->datas->fd <= INT_MAX) {
            size = lseek((int)buf->datas->fd, 0, SEEK_END);
            if (size >= 0) lseek((int)buf->datas->fd, 0, SEEK_SET);
        }
        if (size <= 0 || !describe_dma(&s->format, buf, (uint64_t)size, &desc))
            rc = XDESK_ERR_UNSUPPORTED;
        else if (!s->encoder && !init_video(s, (int)desc.width, (int)desc.height))
            rc = XDESK_ERR_OPEN_FAILED;
        else if (desc.width != (uint32_t)s->cfg.width || desc.height != (uint32_t)s->cfg.height ||
                 !convert(s, &desc))
            rc = XDESK_ERR_ENCODE_FAILED;
        else rc = XDESK_OK;
        s->can_repeat = rc == XDESK_OK;
        recycle(s);
        if (s->failed) rc = XDESK_ERR_OPEN_FAILED;
    } else if (s->active && s->can_repeat && s->last && (force || pts - s->last_pts >= s->cfg.fps))
        rc = XDESK_OK;
    pw_thread_loop_unlock(s->loop);
    if (rc != XDESK_OK) return rc;
    if (force) xdesk_enc_request_keyframe(s->encoder);
    s->last_pts = pts;
    return xdesk_enc_encode_hwframe(s->encoder, s->last, pts, out);
}

int xdesk_wayland_retune(XDeskWayland *s, int32_t kbps) {
    if (!s || kbps <= 0) return XDESK_ERR_INVALID_ARG;
    int rc = s->encoder ? xdesk_enc_set_bitrate(s->encoder, kbps) : XDESK_OK;
    if (rc == XDESK_OK) s->cfg.bitrate_kbps = kbps;
    return rc;
}

void xdesk_wayland_close(XDeskWayland *s) {
    if (!s) return;
    if (s->started) pw_thread_loop_stop(s->loop);
    recycle(s);
    if (s->stream) pw_stream_destroy(s->stream);
    if (s->core) pw_core_disconnect(s->core);
    if (s->context) pw_context_destroy(s->context);
    if (s->loop) pw_thread_loop_destroy(s->loop);
    if (s->pw_initialized) pw_deinit();
    xdesk_enc_close(s->encoder);
    av_frame_free(&s->last);
    if (s->vpp != VA_INVALID_ID) vaDestroyContext(s->display, s->vpp);
    if (s->config != VA_INVALID_ID) vaDestroyConfig(s->display, s->config);
    av_buffer_unref(&s->pool);
    av_buffer_unref(&s->device);
    free(s);
}
