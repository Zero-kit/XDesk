// Headless fixture for frame handoff, decoder recovery and SDL wake events.
#include <libavutil/hwcontext.h>
#include <string.h>

// Simulate a driver which cannot export DRM PRIME. Exercise the actual SDL
// software upload with both readable and unreadable decoder surfaces.
static int transfer_fails;
static int fixture_transfer(AVFrame *dst, const AVFrame *src, int flags) {
    if (transfer_fails || flags || src->format != AV_PIX_FMT_VAAPI) return -1;
    dst->width = src->width;
    dst->height = src->height;
    dst->format = AV_PIX_FMT_NV12;
    if (av_frame_get_buffer(dst, 32) < 0) return -1;
    memset(dst->buf[0]->data, 128, dst->buf[0]->size);
    return 0;
}

#define av_hwframe_map(dst, src, flags) (-1)
#define av_hwframe_transfer_data fixture_transfer
#include "ui_linux.c"
#undef av_hwframe_transfer_data
#undef av_hwframe_map
#include "ui_linux_decode.c"
#include "ui_linux_input.c"

static int check_dma_fallback(void) {
    SDL_Surface *surface = SDL_CreateRGBSurfaceWithFormat(0, 16, 16, 32, SDL_PIXELFORMAT_RGBA32);
    SDL_Renderer *ren = surface ? SDL_CreateSoftwareRenderer(surface) : NULL;
    AVFrame *src = av_frame_alloc();
    AVBufferRef *ref = av_buffer_alloc(1);
    LinuxVideoTexture video = {.format = -1};
    if (!ren || !src || !ref) return 60;
    for (transfer_fails = 0; transfer_fails <= 1; ++transfer_fails) {
        src->format = AV_PIX_FMT_VAAPI;
        src->buf[0] = av_buffer_ref(ref);
        src->height = 16;
        src->width = 15;
        if (publish_mapped_nv12(src, 1)) return 61;
        src->width = 16;
        atomic_store(&g_state.dma_enabled, 1);
        if (!publish_mapped_nv12(src, 1) || av_buffer_get_ref_count(ref) != 2) return 62;
        uint64_t owner = upload_video_frame(ren, &video);
        if (owner != (transfer_fails ? 0 : 1) || !video.texture || video.surface) return 63;
        if (atomic_load(&g_state.dma_enabled) || g_state.frame_ready ||
            g_state.mapped_nv12 || av_buffer_get_ref_count(ref) != 1) return 64;
    }
    release_video_texture(ren, &video);
    av_buffer_unref(&ref);
    av_frame_free(&src);
    SDL_DestroyRenderer(ren);
    SDL_FreeSurface(surface);
    return 0;
}

static int check_queue(int format, uint64_t owner) {
    uint8_t key[] = {0, 0, 1, format == XD_CODEC_HEVC ? 0x26 : 0x65, 1};
    uint8_t delta[] = {0, 0, 1, 0x02, 1};
    if (xdesk_linux_enqueue_frame(key, sizeof(key), format, 1, owner)) return 15;
    for (int i = 1; i < LINUX_FRAME_Q_CAP; ++i) {
        if (xdesk_linux_enqueue_frame(delta, sizeof(delta), format, 0, owner)) return 16;
    }
    if (xdesk_linux_enqueue_frame(delta, sizeof(delta), format, 0, owner) != -1) return 17;
    if (g_state.q_count != LINUX_FRAME_Q_CAP || !g_state.q_wait_key ||
        memcmp(g_state.q[g_state.q_head].data, key, sizeof(key))) return 18;
    // Even once the worker consumes the initial keyframe, loss of one
    // intervening reference means there is no room for another delta.
    free(g_state.q[g_state.q_head].data);
    g_state.q[g_state.q_head].data = NULL;
    g_state.q_head = (g_state.q_head + 1) % LINUX_FRAME_Q_CAP;
    g_state.q_count--;
    if (xdesk_linux_enqueue_frame(delta, sizeof(delta), format, 0, owner) != -1) return 19;
    if (xdesk_linux_enqueue_frame(key, sizeof(key), format, 1, owner) != LINUX_FRAME_Q_CAP - 1) return 20;
    if (g_state.q_count != 1 || g_state.q_wait_key) return 21;
    if (xdesk_linux_enqueue_frame(delta, sizeof(delta), format, 0, owner) || g_state.q_count != 2) return 22;
    return 0;
}

static void *publish_ui_update(void *unused) {
    (void)unused;
    SDL_Delay(25);
    xdesk_linux_set_status("ready", NULL);
    xdesk_linux_set_status(NULL, "active");
    return NULL;
}

static int check_ui_wake_and_clipboard(void) {
    char text[65539];
    memset(text, 'a', 65534);
    memcpy(text + 65534, "\xe4\xb8\xad", 4);
    xdesk_linux_set_clipboard(text);
    if (!g_state.has_pending_clip || strlen(g_state.pending_clip) != 65534) return 26;

    if (SDL_Init(SDL_INIT_EVENTS) != 0) return 27;
    wake_event = SDL_RegisterEvents(1);
    if (wake_event == (Uint32)-1) return 28;
    pthread_t worker;
    if (pthread_create(&worker, NULL, publish_ui_update, NULL)) return 29;
    SDL_Event event;
    int woke = SDL_WaitEventTimeout(&event, 1000);
    pthread_join(worker, NULL);
    if (!woke || event.type != wake_event || strcmp(g_state.status_text, "ready") ||
        strcmp(g_state.stats_text, "active")) return 30;
    if (SDL_PollEvent(&event)) return 31;
    wake_event = 0;
    wake_pending = 0;
    SDL_Quit();
    return 0;
}

int main(void) {
    AVFrame input = {.width = 320, .height = 240};
    AVDRMFrameDescriptor d = {.nb_objects=1, .nb_layers=1};
    d.objects[0] = (AVDRMObjectDescriptor){.fd=7, .size=320*360};
    d.layers[0].format = 0x3231564e; // NV12
    d.layers[0].nb_planes = 2;
    d.layers[0].planes[0].pitch = d.layers[0].planes[1].pitch = 320;
    d.layers[0].planes[1].offset = 320*240;
    EGLint attrs[40];
    if (!dma_attributes(&d, &input, 0, attrs) || attrs[11] != 7 ||
        attrs[19] != 320*240 || attrs[22] != EGL_NONE) return 50;
    d.objects[0].format_modifier = UINT64_C(0x100000002);
    if (dma_attributes(&d, &input, 0, attrs) || !dma_attributes(&d, &input, 1, attrs) ||
        attrs[17] != 2 || attrs[19] != 1 || attrs[30] != EGL_NONE) return 51;
    d.nb_layers = 2;
    d.layers[0].format = 0x20203852; // R8
    d.layers[1].format = 0x38385247; // GR88
    d.layers[0].nb_planes = d.layers[1].nb_planes = 1;
    d.layers[1].planes[0] = d.layers[0].planes[1];
    if (!dma_attributes(&d, &input, 1, attrs)) return 52;
    d.layers[1].planes[0].object_index = 1;
    if (dma_attributes(&d, &input, 1, attrs)) return 53;
    int ui = check_ui_wake_and_clipboard();
    if (ui) return ui;
    atomic_init(&g_state.q_owner, 1);
    int fallback = check_dma_fallback();
    if (fallback) return fallback;
    AVFrame f = {.width=2, .height=2, .format=AV_PIX_FMT_YUV420P10LE};
    if (publish_avframe(&f, 1) != AVERROR(ENOSYS)) return 1;
    f.format = AV_PIX_FMT_P010LE;
    if (publish_avframe(&f, 1) != AVERROR(ENOSYS)) return 2;
    if (decode_failure(XD_CODEC_HEVC, 1, AVERROR(ENOSYS), 1) != RETRY_SOFTWARE) return 3;
    if (decode_failure(XD_CODEC_HEVC, 0, AVERROR(ENOSYS), 1) != FALLBACK_CODEC) return 4;
    if (decode_failure(XD_CODEC_HEVC, 1, AVERROR_INVALIDDATA, 1) != RETRY_KEY) return 5;
    if (decode_failure(XD_CODEC_HEVC, 1, AVERROR_INVALIDDATA, 2) != RETRY_SOFTWARE) return 6;
    if (decode_failure(XD_CODEC_HEVC, 0, AVERROR_INVALIDDATA, 2) != FALLBACK_CODEC) return 7;
    if (decode_failure(XD_CODEC_H264, 0, AVERROR_INVALIDDATA, 2) != FALLBACK_CHROMA) return 8;
    if (decode_failure(XD_CODEC_AV1, 0, AVERROR_INVALIDDATA, 1) != FALLBACK_CODEC) return 9;

    AVFrame *mapped = av_frame_alloc();
    if (!mapped) return 40;
    mapped->width = mapped->height = 2;
    mapped->format = AV_PIX_FMT_NV12;
    if (av_frame_get_buffer(mapped, 32) < 0) return 41;
    mapped->data[0][0] = 71;
    if (!publish_mapped_nv12(mapped, 1) || mapped->buf[0] ||
        !g_state.mapped_nv12 || g_state.mapped_nv12->data[0][0] != 71) return 42;
    av_frame_free(&mapped);
    uint8_t y[] = {10, 18, 20, 25}, u[] = {40}, v[] = {55};
    f.format = AV_PIX_FMT_YUV420P;
    f.data[0] = y; f.data[1] = u; f.data[2] = v;
    f.linesize[0] = 2; f.linesize[1] = f.linesize[2] = 1;
    int rc = publish_avframe(&f, 1);
    if (rc != 0 || !g_state.frame_ready || memcmp(g_state.plane_y,y,sizeof(y)) != 0) return 10;
    if (g_state.frame_owner != 1 || g_state.mapped_nv12) return 11;

    // Switching between two AVC transports must discard pending relay
    // frames, retain the new IDR and reject late output from the worker.
    for (int i=0; i<LINUX_FRAME_Q_CAP; i++) {
        xdesk_linux_enqueue_frame(y, sizeof(y), XD_CODEC_H264, 0, 1);
    }
    xdesk_linux_enqueue_frame(y, sizeof(y), XD_CODEC_H264, 0, 2);
    xdesk_linux_enqueue_frame(y, sizeof(y), XD_CODEC_H264, 0, 1);
    if (g_state.q_count != 1 || g_state.q[g_state.q_head].owner != 2) return 12;
    g_state.frame_ready = 0;
    if (publish_avframe(&f, 1) || g_state.frame_ready) return 13;
    if (publish_avframe(&f, 2) || !g_state.frame_ready || g_state.frame_owner != 2) return 14;
    if ((rc = check_queue(XD_CODEC_H264, 3))) return rc;
    if ((rc = check_queue(XD_CODEC_HEVC, 4))) return rc;
    if ((rc = check_queue(XD_CODEC_AV1, 5))) return rc;
    // Negative FFmpeg steps start at the top row stored at the end of the plane.
    // An odd NV12 width still requires a complete last interleaved UV pair.
    uint8_t inverted_y[] = {7,8,9,0, 4,5,6,0, 1,2,3,0};
    uint8_t inverted_uv[] = {50,60,70,80, 10,20,30,40};
    f = (AVFrame){
        .format = AV_PIX_FMT_NV12, .width = 3, .height = 3,
        .data = {inverted_y + 8, inverted_uv + 4}, .linesize = {-4, -4}
    };
    if (publish_avframe(&f, 5) || g_state.stride_y != 3 || g_state.stride_u != 4 ||
        memcmp(g_state.plane_y, (uint8_t[]){1,2,3,4,5,6,7,8,9}, 9) ||
        memcmp(g_state.plane_u, (uint8_t[]){10,20,30,40,50,60,70,80}, 8)) return 23;
    f.linesize[1] = -3;
    if (publish_avframe(&f, 5) != AVERROR_INVALIDDATA) return 24;

    uint8_t gray[] = {235,16};
    uint8_t neutral[] = {128,128};
    f = (AVFrame){
        .format = AV_PIX_FMT_YUV444P, .width = 1, .height = 2,
        .data = {gray + 1, neutral + 1, neutral + 1}, .linesize = {-1, -1, -1}
    };
    if (publish_avframe(&f, 5) ||
        memcmp(g_state.plane_y, (uint8_t[]){0,0,0,255,255,255,255,255}, 8)) return 25;

    // Limited BT.709, limited BT.601 and full BT.709 reference red.
    uint8_t red[][3] = {{63,102,240}, {81,90,240}, {54,99,255}};
    for (int i = 0; i < 3; ++i) {
        f.height = 1;
        f.colorspace = i == 1 ? AVCOL_SPC_SMPTE170M : AVCOL_SPC_BT709;
        f.color_range = i == 2 ? AVCOL_RANGE_JPEG : AVCOL_RANGE_MPEG;
        for (int j = 0; j < 3; ++j) f.data[j] = &red[i][j];
        if (publish_avframe(&f, 5) || g_state.plane_y[0] < 253 ||
            g_state.plane_y[1] > 2 || g_state.plane_y[2] > 2 || g_state.plane_y[3] != 255) return 26;
    }

    for (int i = 0; i < LINUX_FRAME_Q_CAP; ++i) free(g_state.q[i].data);
    pthread_cond_destroy(&g_state.q_cond);
    pthread_mutex_destroy(&g_state.q_mu);
    pthread_mutex_destroy(&g_state.mu);
    free(g_state.plane_y); free(g_state.plane_u); free(g_state.plane_v);
    return 0;
}
