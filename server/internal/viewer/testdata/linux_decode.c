// Headless fixture. Link only the frame handoff and decoder recovery logic,
// with no SDL initialization, graphics devices or Go callbacks.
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

int main(void) {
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
    pthread_mutex_init(&g_state.mu,NULL);
    int rc = publish_avframe(&f, 1);
    if (rc != 0 || !g_state.frame_ready || memcmp(g_state.plane_y,y,sizeof(y)) != 0) return 10;
    if (g_state.frame_owner != 1) return 11;

    // Switching between two AVC transports must discard pending relay
    // frames, retain the new IDR and reject late output from the worker.
    pthread_mutex_init(&g_state.q_mu, NULL);
    pthread_cond_init(&g_state.q_cond, NULL);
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
    for (int i = 0; i < LINUX_FRAME_Q_CAP; ++i) free(g_state.q[i].data);
    pthread_cond_destroy(&g_state.q_cond);
    pthread_mutex_destroy(&g_state.q_mu);
    pthread_mutex_destroy(&g_state.mu);
    free(g_state.plane_y); free(g_state.plane_u); free(g_state.plane_v);
    return 0;
}
