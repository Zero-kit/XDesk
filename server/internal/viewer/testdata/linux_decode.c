// Headless fixture. Link only the frame handoff and decoder recovery logic,
// with no SDL initialization, graphics devices or Go callbacks.
#include "ui_linux.c"

int main(void) {
    AVFrame f = {.width=2, .height=2, .format=AV_PIX_FMT_YUV420P10LE};
    if (publish_avframe(&f) != AVERROR(ENOSYS)) return 1;
    f.format = AV_PIX_FMT_P010LE;
    if (publish_avframe(&f) != AVERROR(ENOSYS)) return 2;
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
    int rc = publish_avframe(&f);
    if (rc != 0 || !g_state.frame_ready || memcmp(g_state.plane_y,y,sizeof(y)) != 0) return 10;
    pthread_mutex_destroy(&g_state.mu);
    free(g_state.plane_y); free(g_state.plane_u); free(g_state.plane_v);
    return 0;
}
