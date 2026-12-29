// Headless contract test. Exercise real SPA pods, DMA descriptors, the consumer
// and its ownership transitions without claiming hardware or compositor coverage.
#define _GNU_SOURCE
#undef NDEBUG
#include <assert.h>
#include <stdio.h>
#include "xdesk_wayland.h"
#include "wayland_dmabuf.h"
#include <libavutil/hwcontext.h>
#include <libavutil/hwcontext_vaapi.h>
#include <spa/pod/filter.h>

static int gpu_complete, returned, encoded, forced, sync_error;
static int frame_alloc(AVFrame *f) {
    f->format = AV_PIX_FMT_VAAPI;
    f->data[3] = (uint8_t *)(uintptr_t)42;
    return 0;
}
static int check_vpp(const VAProcPipelineParameterBuffer *p) {
    assert(p->surface == 7 && p->output_color_standard == VAProcColorStandardBT709);
    assert(p->input_color_properties.color_range == VA_SOURCE_RANGE_FULL);
    assert(p->output_color_properties.color_range == VA_SOURCE_RANGE_REDUCED);
    return 0;
}
static int return_buffer(void) {
    assert(gpu_complete);
    returned++;
    return 0;
}
static int encode(const AVFrame *f) {
    assert(returned && f && f->format == AV_PIX_FMT_VAAPI && (uintptr_t)f->data[3] == 42);
    encoded++;
    return XDESK_OK;
}

#define pw_thread_loop_lock(loop) ((void)0)
#define pw_thread_loop_unlock(loop) ((void)0)
#define pw_stream_queue_buffer(stream,buf) return_buffer()
#define av_hwframe_get_buffer(pool,dst,flags) frame_alloc(dst)
#define vaCreateSurfaces(d,fmt,w,h,id,n,attrs,count) (*(id) = 7, (void)(attrs), 0)
#define vaCreateBuffer(d,ctx,t,sz,n,val,id) (*(id) = 3, check_vpp(val))
#define vaBeginPicture(d,ctx,id) ((id) == 42 ? 0 : -1)
#define vaRenderPicture(d,ctx,ids,n) (0)
#define vaEndPicture(d,ctx) (0)
#define vaSyncSurface(d,id) (gpu_complete = 1, sync_error)
#define vaDestroyBuffer(d,b) ((void)0)
#define vaDestroySurfaces(d,id,n) ((void)0)
#define xdesk_enc_request_keyframe(enc) (++forced)
#define xdesk_enc_encode_hwframe(enc,frame,pts,out) encode(frame)
#include "xdesk_wayland.c"

static void check_format(void) {
    for (size_t i = 0; i < SPA_N_ELEMENTS(layouts); ++i) {
        uint8_t storage[2048];
        struct spa_pod_builder b = SPA_POD_BUILDER_INIT(storage, sizeof(storage));
        const struct spa_pod *offer = dma_offer(&b, layouts[i].spa);
        const struct spa_pod_prop *mod = spa_pod_find_prop(offer, NULL, SPA_FORMAT_VIDEO_modifier);
        assert(mod && mod->flags & SPA_POD_PROP_FLAG_MANDATORY);
        struct spa_video_info_raw source = {
            .format = layouts[i].spa, .flags = SPA_VIDEO_FLAG_MODIFIER,
            .size = { 320, 240 }, .modifier = DRM_FORMAT_MOD_LINEAR
        };
        const struct spa_pod *fixed = spa_format_video_raw_build(&b, SPA_PARAM_Format, &source);
        struct spa_pod *result = NULL;
        assert(spa_pod_filter(&b, &result, fixed, offer) >= 0 && result);
        struct spa_video_info_raw fmt = {0};
        assert(spa_format_video_raw_parse(result, &fmt) >= 0 && usable_format(&fmt));
        assert(fmt.format == source.format && fmt.size.width == 320 && fmt.size.height == 240);
        fmt.flags = 0;
        assert(!usable_format(&fmt));
        fmt.flags = SPA_VIDEO_FLAG_MODIFIER;
        fmt.modifier = DRM_FORMAT_MOD_INVALID;
        assert(usable_format(&fmt));
        fmt.modifier = 12345;
        assert(!usable_format(&fmt));
    }
}

int main(void) {
    check_format();
    FILE *file = tmpfile();
    assert(file && ftruncate(fileno(file), 4096) == 0);
    struct spa_chunk chunk = { .stride=64, .offset=64, .size=1024 };
    struct spa_data data = { .type=SPA_DATA_DmaBuf, .fd=fileno(file), .mapoffset=16, .chunk=&chunk };
    struct spa_buffer buf = { .n_datas=1, .datas=&data };
    struct pw_buffer pending = { .buffer=&buf };
    XDeskWayland s = { .active=true, .pending=&pending,
        .cfg={.width=16, .height=16, .fps=60}, .encoder=(XDeskEncContext *)&buf,
        .format={ .format=SPA_VIDEO_FORMAT_BGRx, .size={16,16}, .flags=SPA_VIDEO_FLAG_MODIFIER } };
    VADRMPRIMESurfaceDescriptor desc;
    assert(describe_dma(&s.format, &buf, 4096, &desc));
    assert(desc.layers[0].offset[0] == 80 && desc.layers[0].pitch[0] == 64);
    assert(desc.layers[0].drm_format == DRM_FORMAT_XRGB8888 && desc.fourcc == VA_FOURCC_BGRX);
    assert(!describe_dma(&s.format, &buf, 1103, &desc));
    data.type = SPA_DATA_MemFd;
    assert(!describe_dma(&s.format, &buf, 4096, &desc));
    data.type = SPA_DATA_DmaBuf;
    chunk.stride = -64;
    assert(!describe_dma(&s.format, &buf, 4096, &desc));
    chunk.stride = 64;
    struct spa_meta_region crop = {.region = {.size = {8, 8}}};
    struct spa_meta meta = {.type=SPA_META_VideoCrop, .size=sizeof(crop), .data=&crop};
    buf.metas = &meta;
    buf.n_metas = 1;
    assert(!describe_dma(&s.format, &buf, 4096, &desc));
    buf.n_metas = 0;

    XDeskEncodedPacket pkt;
    assert(xdesk_wayland_next(&s, 0, 1, &pkt) == XDESK_OK);
    assert(!s.pending && returned == 1 && encoded == 1 && forced == 1);
    assert(xdesk_wayland_next(&s, 1, 0, &pkt) == XDESK_ERR_AGAIN);
    assert(xdesk_wayland_next(&s, 2, 1, &pkt) == XDESK_OK && forced == 2);
    assert(xdesk_wayland_next(&s, 62, 0, &pkt) == XDESK_OK && encoded == 3);
    state_changed(&s, PW_STREAM_STATE_STREAMING, PW_STREAM_STATE_PAUSED, NULL);
    state_changed(&s, PW_STREAM_STATE_PAUSED, PW_STREAM_STATE_STREAMING, NULL);
    assert(xdesk_wayland_next(&s, 63, 1, &pkt) == XDESK_ERR_AGAIN);
    s.pending = &pending;
    gpu_complete = 0;
    sync_error = VA_STATUS_ERROR_OPERATION_FAILED;
    assert(xdesk_wayland_next(&s, 63, 0, &pkt) == XDESK_ERR_ENCODE_FAILED);
    assert(!s.pending && returned == 2 && encoded == 3);
    s.pending = &pending;
    removed(&s, &pending);
    assert(!s.pending);
    s.active = false;
    assert(xdesk_wayland_next(&s, 64, 1, &pkt) == XDESK_ERR_AGAIN);
    s.failed = true;
    assert(xdesk_wayland_next(&s, 65, 1, &pkt) == XDESK_ERR_OPEN_FAILED);
    av_frame_free(&s.last);
    fclose(file);
    return 0;
}
