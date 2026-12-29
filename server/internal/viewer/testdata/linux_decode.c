// Headless fixture for frame handoff, decoder recovery and SDL wake events.
#include "ui_linux.c"
#include "ui_linux_decode.c"
#include "ui_linux_input.c"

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
    int ui = check_ui_wake_and_clipboard();
    if (ui) return ui;
    atomic_init(&g_state.q_owner, 1);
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

    uint8_t y[] = {10, 18, 20, 25}, u[] = {40}, v[] = {55};
    f.format = AV_PIX_FMT_YUV420P;
    f.data[0] = y; f.data[1] = u; f.data[2] = v;
    f.linesize[0] = 2; f.linesize[1] = f.linesize[2] = 1;
    int rc = publish_avframe(&f, 1);
    if (rc != 0 || !g_state.frame_ready || memcmp(g_state.plane_y,y,sizeof(y)) != 0) return 10;
    if (g_state.frame_owner != 1) return 11;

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
