#pragma once

#include "ui_linux.h"
#include <SDL2/SDL.h>
#include <pthread.h>
#include <stdatomic.h>

typedef struct {
    uint8_t *data;
    int len;
    int format;
    int keyframe;
    uint64_t owner;
} LinuxFrameNode;

typedef struct {
    pthread_mutex_t mu;
    int running;
    int closed;
    int clipboard_enabled;
    int audio_enabled;
    int fullscreen;
    int rotation;
    int video_w;
    int video_h;
    int win_w;
    int win_h;

    char base_title[256];
    int view_only;
    const char *view_label;
    char display_name[128];
    int tab_count, tab_active, tab_management, tabs_dirty;
    uint32_t tab_ids[XD_TAB_MAX];
    uint8_t tab_pixels[XD_TAB_MAX * XD_TAB_W * XD_TAB_H * 4];
    char status_text[256];
    char stats_text[256];
    char cursor_shape[32];
    char pending_clip[65536];
    int has_pending_clip;
    int title_dirty;
    int cursor_dirty;
    int cursor_img_dirty;
    uint8_t *cursor_rgba;
    int cursor_w;
    int cursor_h;
    int cursor_hot_x;
    int cursor_hot_y;
    int lock_dirty;
    int want_lock;
    int unlock_x, unlock_y;
    int show_metrics;
    int metrics_dirty;
    uint8_t *metrics_rgba;
    int metrics_w;
    int metrics_h;
    int stream_hint_dirty;
    uint8_t stream_hint_rgba[XD_HINT_W * XD_HINT_H * 4];

    // Decoded YUV/NV12 frame handoff to SDL main thread
    atomic_int dma_enabled;
    struct AVFrame *mapped_nv12; // owns its VAAPI surface until SDL consumes or supersedes it
    int frame_ready;
    uint64_t frame_owner;
    int frame_is_nv12;
    SDL_YUV_CONVERSION_MODE frame_yuv_mode;
    int frame_w;
    int frame_h;
    uint8_t *plane_y;
    int stride_y;
    uint8_t *plane_u;
    int stride_u;
    uint8_t *plane_v;
    int stride_v;
    size_t buf_y_cap;
    size_t buf_u_cap;
    size_t buf_v_cap;

    // Preserve an intact prefix until a new keyframe supersedes it.
    #define LINUX_FRAME_Q_CAP 3
    pthread_mutex_t q_mu;
    pthread_cond_t q_cond;
    LinuxFrameNode q[LINUX_FRAME_Q_CAP];
    int q_head;
    int q_tail;
    int q_count;
    int q_stop;
    int q_wait_key;
    _Atomic uint64_t q_owner;

    // Audio
    pthread_mutex_t audio_mu;
    SDL_AudioDeviceID audio_dev;

    // Gamepad rumble queue (written from Go control thread, consumed on SDL main thread)
    int rumble_dirty[4];
    uint8_t rumble_large[4];
    uint8_t rumble_small[4];
} LinuxViewerState;

extern LinuxViewerState g_state;
void xdesk_linux_wake(void);
int xdesk_linux_full709(const struct AVFrame *frame);
// Caller holds g_state.mu and supplies a readable NV12 or planar 4:2:0 frame.
int xdesk_linux_store_full709(const struct AVFrame *frame);
void *xdesk_linux_decode_worker(void *arg);
uint16_t xdesk_linux_scancode_to_vk(SDL_Scancode sc);
