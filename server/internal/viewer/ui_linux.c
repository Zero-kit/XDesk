//go:build linux && !android && cgo

#if defined(__linux__) && !defined(__ANDROID__)

#include "ui_linux_internal.h"
#include "motion_linux.h"

#include <SDL2/SDL.h>
#include <libavutil/frame.h>
#include "dmabuf_linux.h"
#include <pthread.h>
#include <stdint.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// Network callbacks can arrive before SDL starts or while it shuts down.
LinuxViewerState g_state = {
    .mu = PTHREAD_MUTEX_INITIALIZER,
    .q_mu = PTHREAD_MUTEX_INITIALIZER,
    .q_cond = PTHREAD_COND_INITIALIZER,
    .audio_mu = PTHREAD_MUTEX_INITIALIZER,
};
static pthread_mutex_t wake_mu = PTHREAD_MUTEX_INITIALIZER;
static Uint32 wake_event;
static int wake_pending;
static int close_requested; // guarded by g_state.mu

void xdesk_linux_wake(void) {
    pthread_mutex_lock(&wake_mu);
    if (wake_event && !wake_pending) {
        SDL_Event event = {0};
        event.type = wake_event;
        wake_pending = SDL_PushEvent(&event) == 1;
    }
    pthread_mutex_unlock(&wake_mu);
}

void xdesk_linux_close(void) {
    pthread_mutex_lock(&g_state.mu);
    close_requested = 1;
    g_state.running = 0;
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

static void limit_wait(int *timeout, int delay) {
    if (*timeout < 0 || delay < *timeout) *timeout = delay;
}
static pthread_t g_decode_thread;
static int g_decode_started = 0;
static uint8_t *g_icon_rgba = NULL;
static int g_icon_w = 0;
static int g_icon_h = 0;
static int g_init_win_set = 0;
static int g_init_win_x = 0;
static int g_init_win_y = 0;
static int g_init_win_w = 1280;
static int g_init_win_h = 800;
static int g_init_win_has_pos = 0;
static int g_init_win_max = 0;

void xdesk_linux_set_initial_window(int x, int y, int w, int h, int has_pos, int maximized) {
    if (w >= 760 && h >= 460) {
        g_init_win_set = 1;
        g_init_win_x = x;
        g_init_win_y = y;
        g_init_win_w = w;
        g_init_win_h = h;
        g_init_win_has_pos = has_pos != 0;
        g_init_win_max = maximized != 0;
    }
}

void xdesk_linux_set_stream_hint(const uint8_t *rgba) {
    pthread_mutex_lock(&g_state.mu);
    memcpy(g_state.stream_hint_rgba, rgba, sizeof(g_state.stream_hint_rgba));
    g_state.stream_hint_dirty = 1;
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

void xdesk_linux_set_metrics_rgba(const uint8_t *rgba, int w, int h) {
    if (!rgba || w <= 0 || h <= 0) return;
    size_t sz = (size_t)w * (size_t)h * 4;
    pthread_mutex_lock(&g_state.mu);
    uint8_t *buf = g_state.closed ? NULL : (uint8_t *)realloc(g_state.metrics_rgba, sz);
    if (buf) {
        memcpy(buf, rgba, sz);
        g_state.metrics_rgba = buf;
        g_state.metrics_w = w;
        g_state.metrics_h = h;
        g_state.metrics_dirty = 1;
    }
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

void xdesk_linux_set_icon(const uint8_t *rgba, int w, int h) {
    free(g_icon_rgba);
    g_icon_rgba = NULL;
    g_icon_w = 0;
    g_icon_h = 0;
    if (!rgba || w <= 0 || h <= 0) return;
    size_t sz = (size_t)w * (size_t)h * 4;
    g_icon_rgba = (uint8_t *)malloc(sz);
    if (!g_icon_rgba) return;
    memcpy(g_icon_rgba, rgba, sz);
    g_icon_w = w;
    g_icon_h = h;
}

static void compute_video_rect(int win_w, int win_h, int vid_w, int vid_h, int rot, SDL_Rect *out) {
    out->x = 0;
    out->y = 0;
    out->w = win_w;
    out->h = win_h;
    if (win_w <= 0 || win_h <= 0 || vid_w <= 0 || vid_h <= 0) return;
    int swap = (rot == 90 || rot == 270);
    double dw = swap ? (double)vid_h : (double)vid_w;
    double dh = swap ? (double)vid_w : (double)vid_h;
    double wr = (double)win_w / (double)win_h;
    double vr = dw / dh;
    if (wr > vr) {
        int w = (int)((double)win_h * vr);
        out->x = (win_w - w) / 2;
        out->w = w;
    } else {
        int h = (int)((double)win_w / vr);
        out->y = (win_h - h) / 2;
        out->h = h;
    }
}

static void norm_mouse(SDL_Rect vr, int mx, int my, double *nx, double *ny) {
    double x = vr.w > 1 ? (double)(mx - vr.x) / (double)(vr.w - 1) : 0.5;
    double y = vr.h > 1 ? (double)(my - vr.y) / (double)(vr.h - 1) : 0.5;
    if (x < 0.0) x = 0.0;
    if (x > 1.0) x = 1.0;
    if (y < 0.0) y = 0.0;
    if (y > 1.0) y = 1.0;
    *nx = x;
    *ny = y;
}

static int mouse_focused_on_video(SDL_Window *win) {
    return !g_state.view_only && SDL_GetKeyboardFocus() == win && SDL_GetMouseFocus() == win &&
        !(SDL_GetWindowFlags(win) & (SDL_WINDOW_HIDDEN | SDL_WINDOW_MINIMIZED));
}

static void sync_local_clipboard(void) {
    if (g_state.view_only || !g_state.clipboard_enabled) return;
    char *txt = SDL_HasClipboardText() ? SDL_GetClipboardText() : NULL;
    if (txt && txt[0]) xdeskLinuxOnClipboard(txt);
    else xdeskLinuxSyncClipboardImage();
    if (txt) SDL_free(txt);
}

static SDL_atomic_t restore_pointer;
void xdesk_linux_restore_pointer(void) {
    SDL_AtomicSet(&restore_pointer, 1);
    xdesk_linux_wake();
}

static void set_mouse_lock(SDL_Window *win, int *locked, int want) {
    int next = want && mouse_focused_on_video(win);
    if (*locked == next || SDL_SetRelativeMouseMode(next ? SDL_TRUE : SDL_FALSE) != 0) return;
    *locked = next;
    SDL_FlushEvent(SDL_MOUSEMOTION);
    xdeskViewerResetMouseMotion();
}

static SDL_SystemCursor sdl_cursor_for_shape(const char *shape) {
    if (!shape) return SDL_SYSTEM_CURSOR_ARROW;
    if (strcmp(shape, "pointer") == 0) return SDL_SYSTEM_CURSOR_HAND;
    if (strcmp(shape, "text") == 0) return SDL_SYSTEM_CURSOR_IBEAM;
    if (strcmp(shape, "crosshair") == 0) return SDL_SYSTEM_CURSOR_CROSSHAIR;
    if (strcmp(shape, "ew-resize") == 0 || strcmp(shape, "col-resize") == 0) return SDL_SYSTEM_CURSOR_SIZEWE;
    if (strcmp(shape, "ns-resize") == 0 || strcmp(shape, "row-resize") == 0) return SDL_SYSTEM_CURSOR_SIZENS;
    if (strcmp(shape, "nwse-resize") == 0) return SDL_SYSTEM_CURSOR_SIZENWSE;
    if (strcmp(shape, "nesw-resize") == 0) return SDL_SYSTEM_CURSOR_SIZENESW;
    if (strcmp(shape, "wait") == 0) return SDL_SYSTEM_CURSOR_WAIT;
    if (strcmp(shape, "grab") == 0 || strcmp(shape, "grabbing") == 0 || strcmp(shape, "move") == 0) return SDL_SYSTEM_CURSOR_SIZEALL;
    if (strcmp(shape, "not-allowed") == 0) return SDL_SYSTEM_CURSOR_NO;
    return SDL_SYSTEM_CURSOR_ARROW;
}

static void refresh_window_title(SDL_Window *win, const char *hint) {
    char buf[768];
    pthread_mutex_lock(&g_state.mu);
    const char *base = g_state.base_title[0] ? g_state.base_title : "XDesk";
    char res_buf[32] = "";
    if (g_state.video_w > 0 && g_state.video_h > 0) {
        snprintf(res_buf, sizeof(res_buf), " · %d×%d", g_state.video_w, g_state.video_h);
    }
    if (g_state.display_name[0] && g_state.status_text[0]) {
        snprintf(buf, sizeof(buf), "%s [%s] — %s", base, g_state.display_name, g_state.status_text);
    } else if (g_state.status_text[0]) {
        snprintf(buf, sizeof(buf), "%s — %s", base, g_state.status_text);
    } else if (hint) {
        snprintf(buf, sizeof(buf), "%s — %s", base, hint);
    } else if (g_state.display_name[0] && g_state.stats_text[0]) {
        snprintf(buf, sizeof(buf), "%s [%s] — %s%s", base, g_state.display_name, g_state.stats_text, res_buf);
    } else if (g_state.stats_text[0]) {
        snprintf(buf, sizeof(buf), "%s — %s%s", base, g_state.stats_text, res_buf);
    } else {
        snprintf(buf, sizeof(buf), "%s", base);
    }
    if (g_state.view_only && g_state.view_label) {
        size_t len = strlen(buf);
        snprintf(buf + len, sizeof(buf) - len, " · %s", g_state.view_label);
    }
    g_state.title_dirty = 0;
    pthread_mutex_unlock(&g_state.mu);
    SDL_SetWindowTitle(win, buf);
}

typedef struct {
    SDL_GameController *ctrl;
    SDL_JoystickID instance_id;
    int has_last;
    uint16_t buttons;
    uint8_t lt, rt;
    int16_t lx, ly, rx, ry;
} LinuxGamepadSlot;

static int16_t sdl_neg_axis(int16_t v) {
    if (v == -32768) return 32767;
    return (int16_t)(-v);
}

static uint8_t sdl_trigger_u8(int16_t v) {
    if (v <= 0) return 0;
    int r = ((int)v * 255 + 16383) / 32767;
    if (r > 255) r = 255;
    return (uint8_t)r;
}

static void linux_gamepad_try_open(LinuxGamepadSlot slots[4], int joy_index) {
    if (!SDL_IsGameController(joy_index)) return;
    SDL_JoystickID id = SDL_JoystickGetDeviceInstanceID(joy_index);
    for (int i = 0; i < 4; i++) {
        if (slots[i].ctrl && slots[i].instance_id == id) return;
    }
    for (int i = 0; i < 4; i++) {
        if (!slots[i].ctrl) {
            SDL_GameController *gc = SDL_GameControllerOpen(joy_index);
            if (gc) {
                slots[i].ctrl = gc;
                slots[i].instance_id = SDL_JoystickInstanceID(SDL_GameControllerGetJoystick(gc));
                slots[i].has_last = 0;
            }
            return;
        }
    }
}

static void linux_gamepad_close_by_id(LinuxGamepadSlot slots[4], SDL_JoystickID id) {
    for (int i = 0; i < 4; i++) {
        if (slots[i].ctrl && slots[i].instance_id == id) {
            SDL_GameControllerRumble(slots[i].ctrl, 0, 0, 0);
            SDL_GameControllerClose(slots[i].ctrl);
            memset(&slots[i], 0, sizeof(slots[i]));
            xdeskLinuxDetachGamepad(i);
            return;
        }
    }
}

static void linux_gamepad_poll(LinuxGamepadSlot slots[4]) {
    for (int i = 0; i < 4; i++) {
        SDL_GameController *gc = slots[i].ctrl;
        if (!gc) continue;
        uint16_t mask = 0;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_DPAD_UP)) mask |= 0x0001;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_DPAD_DOWN)) mask |= 0x0002;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_DPAD_LEFT)) mask |= 0x0004;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_DPAD_RIGHT)) mask |= 0x0008;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_START)) mask |= 0x0010;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_BACK)) mask |= 0x0020;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_LEFTSTICK)) mask |= 0x0040;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_RIGHTSTICK)) mask |= 0x0080;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_LEFTSHOULDER)) mask |= 0x0100;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_RIGHTSHOULDER)) mask |= 0x0200;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_GUIDE)) mask |= 0x0400;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_A)) mask |= 0x1000;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_B)) mask |= 0x2000;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_X)) mask |= 0x4000;
        if (SDL_GameControllerGetButton(gc, SDL_CONTROLLER_BUTTON_Y)) mask |= 0x8000;

        uint8_t lt = sdl_trigger_u8(SDL_GameControllerGetAxis(gc, SDL_CONTROLLER_AXIS_TRIGGERLEFT));
        uint8_t rt = sdl_trigger_u8(SDL_GameControllerGetAxis(gc, SDL_CONTROLLER_AXIS_TRIGGERRIGHT));
        int16_t lx = SDL_GameControllerGetAxis(gc, SDL_CONTROLLER_AXIS_LEFTX);
        int16_t ly = sdl_neg_axis(SDL_GameControllerGetAxis(gc, SDL_CONTROLLER_AXIS_LEFTY));
        int16_t rx = SDL_GameControllerGetAxis(gc, SDL_CONTROLLER_AXIS_RIGHTX);
        int16_t ry = sdl_neg_axis(SDL_GameControllerGetAxis(gc, SDL_CONTROLLER_AXIS_RIGHTY));

        if (!slots[i].has_last ||
            slots[i].buttons != mask || slots[i].lt != lt || slots[i].rt != rt ||
            slots[i].lx != lx || slots[i].ly != ly || slots[i].rx != rx || slots[i].ry != ry) {
            slots[i].has_last = 1;
            slots[i].buttons = mask;
            slots[i].lt = lt;
            slots[i].rt = rt;
            slots[i].lx = lx;
            slots[i].ly = ly;
            slots[i].rx = rx;
            slots[i].ry = ry;
            xdeskLinuxOnGamepad(i, mask, lt, rt, lx, ly, rx, ry);
        }
    }
}

void xdesk_linux_gamepad_rumble(int index, uint8_t large, uint8_t small) {
    if (index < 0 || index > 3) return;
    pthread_mutex_lock(&g_state.mu);
    g_state.rumble_large[index] = large;
    g_state.rumble_small[index] = small;
    g_state.rumble_dirty[index] = 1;
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

typedef struct {
    Uint8 local_keys[SDL_NUM_SCANCODES];
    uint32_t tab_pressed;
    int mouse_mode;
    int cur_lock;
    int remote_cursor_in_video;
    double wheel_x;
    double wheel_y;
    SDL_Point aligned_cursor;
    int cursor_visible;
    int screenshot;
    int stream_hint_visible;
    int needs_redraw;
    int hint_index;
} LinuxInteraction;

typedef struct {
    SDL_Rect video_rect;
    SDL_Rect hint_rect;
    SDL_Rect view_button;
    int view_button_visible;
    int view_hover;
    int tabs_visible;
    int tab_left;
    int tab_width;
    int tab_count;
    int management_tab;
    int active_tab;
    const uint32_t *tab_ids;
    int local_controls;
    int want_lock;
} LinuxEventTargets;

enum { DMA_RETIRE_LIMIT = 4 };

typedef struct {
    SDL_Texture *texture;
    AVFrame *surface;
    EGLSyncKHR fence;
} LinuxRetiredTexture;

typedef struct {
    SDL_Texture *texture;
    DmaAPI dma;
    AVFrame *surface;
    LinuxRetiredTexture retired[DMA_RETIRE_LIMIT];
    int retired_count;
    int retire_delay_ms;
    int width;
    int height;
    int format;
    SDL_YUV_CONVERSION_MODE yuv_mode;
} LinuxVideoTexture;

static SDL_Window *create_viewer_window(void) {
    int init_w = g_init_win_set ? g_init_win_w : 1280;
    int init_h = g_init_win_set ? g_init_win_h : 800;
    int init_x = (g_init_win_set && g_init_win_has_pos) ? g_init_win_x : SDL_WINDOWPOS_CENTERED;
    int init_y = (g_init_win_set && g_init_win_has_pos) ? g_init_win_y : SDL_WINDOWPOS_CENTERED;
    Uint32 win_flags = SDL_WINDOW_SHOWN | SDL_WINDOW_RESIZABLE | SDL_WINDOW_ALLOW_HIGHDPI;
    if (g_init_win_set && g_init_win_max) {
        win_flags |= SDL_WINDOW_MAXIMIZED;
    }
    g_state.win_w = init_w;
    g_state.win_h = init_h;
    SDL_Window *win = SDL_CreateWindow(
        g_state.base_title[0] ? g_state.base_title : "XDesk",
        init_x, init_y, init_w, init_h,
        win_flags
    );
    if (!win) {
        fprintf(stderr, "[viewer/linux] SDL_CreateWindow failed: %s\n", SDL_GetError());
        return NULL;
    }
    if (g_icon_rgba && g_icon_w > 0 && g_icon_h > 0) {
        SDL_Surface *iconSurf = SDL_CreateRGBSurfaceWithFormatFrom(
            g_icon_rgba, g_icon_w, g_icon_h, 32, g_icon_w * 4, SDL_PIXELFORMAT_RGBA32
        );
        if (iconSurf) {
            SDL_SetWindowIcon(win, iconSurf);
            SDL_FreeSurface(iconSurf);
        }
    }
    return win;
}

static void start_viewer_audio(void) {
    SDL_AudioSpec want;
    SDL_zero(want);
    want.freq = 48000;
    want.format = AUDIO_S16SYS;
    want.channels = 2;
    want.samples = 512;
    SDL_AudioDeviceID adev = SDL_OpenAudioDevice(NULL, 0, &want, NULL, 0);
    if (adev != 0) {
        pthread_mutex_lock(&g_state.audio_mu);
        g_state.audio_dev = adev;
        pthread_mutex_unlock(&g_state.audio_mu);
        SDL_PauseAudioDevice(adev, 0);
    }
}

static int process_window_events(SDL_Window *win, LinuxGamepadSlot *gamepads, int fixed_share,
    const LinuxEventTargets *targets, LinuxInteraction *interaction,
    const char *enable_view_hint, const char *resume_hint, const SDL_Event *pending) {
    SDL_Event ev;
    int handled = 0;
    for (;;) {
        if (pending) {
            ev = *pending;
            pending = NULL;
        } else if (!SDL_PollEvent(&ev)) {
            break;
        }
        handled = 1;
        if (ev.type == wake_event) {
            pthread_mutex_lock(&wake_mu);
            wake_pending = 0;
            pthread_mutex_unlock(&wake_mu);
            continue;
        }
        if (ev.type == SDL_WINDOWEVENT && ev.window.event == SDL_WINDOWEVENT_FOCUS_LOST) interaction->tab_pressed = 0;
        if (ev.type == SDL_QUIT) {
            pthread_mutex_lock(&g_state.mu);
            g_state.running = 0;
            pthread_mutex_unlock(&g_state.mu);
        } else if (gamepads && ev.type == SDL_CONTROLLERDEVICEADDED) {
            linux_gamepad_try_open(gamepads, ev.cdevice.which);
        } else if (gamepads && ev.type == SDL_CONTROLLERDEVICEREMOVED) {
            linux_gamepad_close_by_id(gamepads, ev.cdevice.which);
        } else if (ev.type == SDL_DROPFILE) {
            if (ev.drop.file) {
                xdeskLinuxOnDropFile(ev.drop.file);
                SDL_free(ev.drop.file);
            }
        } else if (ev.type == SDL_WINDOWEVENT) {
            if (ev.window.event == SDL_WINDOWEVENT_SIZE_CHANGED) {
                pthread_mutex_lock(&g_state.mu);
                g_state.win_w = ev.window.data1;
                g_state.win_h = ev.window.data2;
                pthread_mutex_unlock(&g_state.mu);
                interaction->needs_redraw = 1;
            } else if (ev.window.event == SDL_WINDOWEVENT_EXPOSED) {
                interaction->needs_redraw = 1;
            } else if (ev.window.event == SDL_WINDOWEVENT_MINIMIZED) {
                set_mouse_lock(win, &interaction->cur_lock, 0);
                xdeskLinuxHidden(1);
            } else if (ev.window.event == SDL_WINDOWEVENT_RESTORED) {
                xdeskLinuxHidden(0);
                interaction->needs_redraw = 1;
            } else if (ev.window.event == SDL_WINDOWEVENT_FOCUS_LOST) {
                interaction->aligned_cursor.x = -1;
                interaction->wheel_x = interaction->wheel_y = 0;
                set_mouse_lock(win, &interaction->cur_lock, 0);
                xdeskLinuxResetInput();
            } else if (ev.window.event == SDL_WINDOWEVENT_FOCUS_GAINED || ev.window.event == SDL_WINDOWEVENT_ENTER) {
                set_mouse_lock(win, &interaction->cur_lock, interaction->mouse_mode == 1 || (interaction->mouse_mode == 0 && targets->want_lock));
                if (ev.window.event == SDL_WINDOWEVENT_FOCUS_GAINED) sync_local_clipboard();
            }
        } else if (ev.type == SDL_MOUSEMOTION) {
            if (SDL_GetKeyboardFocus() != win || g_state.view_only) continue;
            if (!interaction->cur_lock && interaction->aligned_cursor.x >= 0) {
                if (ev.motion.x == interaction->aligned_cursor.x && ev.motion.y == interaction->aligned_cursor.y) continue;
                interaction->aligned_cursor.x = -1;
            }
            SDL_Point moved = {ev.motion.x, ev.motion.y};
            if (!interaction->cur_lock && !ev.motion.state && interaction->stream_hint_visible && SDL_PointInRect(&moved, &targets->hint_rect)) continue;
            if (interaction->tab_pressed || (targets->tabs_visible && !ev.motion.state && ev.motion.y < XD_TAB_H &&
                ev.motion.x >= targets->tab_left && ev.motion.x < targets->tab_left + targets->tab_width * targets->tab_count)) continue;
            if (interaction->cur_lock) {
                if (ev.motion.xrel != 0 || ev.motion.yrel != 0) {
                    xdeskLinuxOnMouseRel(ev.motion.xrel, ev.motion.yrel);
                }
            } else {
                double nx, ny;
                norm_mouse(targets->video_rect, ev.motion.x, ev.motion.y, &nx, &ny);
                xdeskLinuxOnMouseMove(nx, ny);
            }
        } else if (ev.type == SDL_MOUSEBUTTONDOWN || ev.type == SDL_MOUSEBUTTONUP) {
            int down = (ev.type == SDL_MOUSEBUTTONDOWN) ? 1 : 0;
            uint32_t mask = ev.button.button > 0 && ev.button.button <= 32 ? 1u << (ev.button.button - 1) : 0;
            if (down) interaction->tab_pressed &= ~mask;
            if (!down && (interaction->tab_pressed & mask)) {
                interaction->tab_pressed &= ~mask;
                continue;
            }
            SDL_Point clicked = {ev.button.x, ev.button.y};
            if (!interaction->cur_lock && interaction->stream_hint_visible && down && ev.button.button == SDL_BUTTON_LEFT &&
                SDL_PointInRect(&clicked, &targets->hint_rect)) {
                interaction->tab_pressed |= mask;
                if (clicked.x >= targets->hint_rect.x + targets->hint_rect.w - 42) interaction->stream_hint_visible = 0;
                interaction->needs_redraw = 1;
                continue;
            }
            if (down && ev.button.button == SDL_BUTTON_LEFT && targets->view_button_visible &&
                SDL_PointInRect(&clicked, &targets->view_button)) {
                interaction->tab_pressed |= mask;
                g_state.view_only = !g_state.view_only;
                xdeskLinuxSetViewOnly(g_state.view_only);
                interaction->hint_index = 2; // Discard launch hints for the previous input policy.
                set_mouse_lock(win, &interaction->cur_lock, interaction->mouse_mode == 1 || (interaction->mouse_mode == 0 && targets->want_lock));
                refresh_window_title(win, g_state.view_only ? resume_hint : enable_view_hint);
                interaction->needs_redraw = 1;
                continue;
            }
            int x = ev.button.x - targets->tab_left;
            if (down && targets->tabs_visible && x >= 0 && x < targets->tab_width * targets->tab_count &&
                ev.button.y >= 0 && ev.button.y < XD_TAB_H) {
                int i = x / targets->tab_width;
                interaction->tab_pressed |= mask;
                if (i == targets->management_tab && ev.button.button == SDL_BUTTON_LEFT) {
                    xdeskLinuxManageDisplay(0);
                } else if (i != targets->management_tab && ev.button.button == SDL_BUTTON_RIGHT) {
                    xdeskLinuxManageDisplay(targets->tab_ids[i]);
                } else if (i != targets->active_tab && ev.button.button == SDL_BUTTON_LEFT) {
                    xdeskLinuxSelectDisplay(targets->tab_ids[i]);
                }
                interaction->needs_redraw = 1;
                continue;
            }
            int btn = 0;
            if (ev.button.button == SDL_BUTTON_RIGHT) btn = 2;
            else if (ev.button.button == SDL_BUTTON_MIDDLE) btn = 1;
            else if (ev.button.button == SDL_BUTTON_X1) btn = 3;
            else if (ev.button.button == SDL_BUTTON_X2) btn = 4;
            if (interaction->cur_lock) {
                xdeskLinuxOnMouseButtonRel(btn, down);
            } else {
                double nx, ny;
                norm_mouse(targets->video_rect, ev.button.x, ev.button.y, &nx, &ny);
                xdeskLinuxOnMouseButton(btn, down, nx, ny);
            }
        } else if (ev.type == SDL_MOUSEWHEEL) {
            if (g_state.view_only || SDL_GetKeyboardFocus() != win || targets->local_controls) continue;
            double scale = ev.wheel.direction == SDL_MOUSEWHEEL_FLIPPED ? -120.0 : 120.0;
#if SDL_VERSION_ATLEAST(2, 0, 18)
            interaction->wheel_x += scale * ev.wheel.preciseX;
            interaction->wheel_y += scale * ev.wheel.preciseY;
#else
            interaction->wheel_x += scale * ev.wheel.x;
            interaction->wheel_y += scale * ev.wheel.y;
#endif
            int dx = (int)interaction->wheel_x, dy = (int)interaction->wheel_y;
            interaction->wheel_x -= dx;
            interaction->wheel_y -= dy;
            if (dx || dy) xdeskLinuxOnWheel(dx, dy);
        } else if (ev.type == SDL_KEYDOWN || ev.type == SDL_KEYUP) {
            int down = (ev.type == SDL_KEYDOWN) ? 1 : 0;
            int is_repeat = ev.key.repeat ? 1 : 0;
            SDL_Scancode key = ev.key.keysym.scancode;
            if ((unsigned)key >= SDL_NUM_SCANCODES) continue;
            if ((!down || is_repeat) && interaction->local_keys[key]) {
                if (!down) interaction->local_keys[key] = 0;
                continue;
            }
            if (down && !is_repeat) {
                SDL_Keymod mod = ev.key.keysym.mod;
                int ctrl_alt = (mod & KMOD_CTRL) && (mod & KMOD_ALT);
                interaction->local_keys[key] = 1;
                if (key == SDL_SCANCODE_F11 || (ctrl_alt && key == SDL_SCANCODE_F)) {
                    g_state.fullscreen = !g_state.fullscreen;
                    SDL_SetWindowFullscreen(win, g_state.fullscreen ? SDL_WINDOW_FULLSCREEN_DESKTOP : 0);
                    interaction->needs_redraw = 1;
                    continue;
                }
                if ((mod & KMOD_CTRL) && (mod & KMOD_SHIFT) && key == SDL_SCANCODE_I) {
                    pthread_mutex_lock(&g_state.mu);
                    g_state.show_metrics = !g_state.show_metrics;
                    int visible = g_state.show_metrics;
                    pthread_mutex_unlock(&g_state.mu);
                    xdeskMetricsVisible(visible);
                    interaction->needs_redraw = 1;
                    continue;
                }
                if (ctrl_alt) {
                    if (key == SDL_SCANCODE_O) {
                        set_mouse_lock(win, &interaction->cur_lock, 0);
                        SDL_ShowCursor(SDL_ENABLE);
                        interaction->cursor_visible = 1;
                        SDL_AtomicSet(&restore_pointer, 0);
                        int flags = xdeskLinuxSessionMenu();
                        if (flags >= 0) {
                            g_state.clipboard_enabled = flags & XD_MENU_CLIPBOARD;
                            interaction->remote_cursor_in_video = (flags & XD_MENU_REMOTE_CURSOR) != 0;
                            if (flags & XD_MENU_SCREENSHOT) interaction->screenshot = 1;
                        }
                        set_mouse_lock(win, &interaction->cur_lock, interaction->mouse_mode == 1 || (interaction->mouse_mode == 0 && targets->want_lock));
                        interaction->needs_redraw = 1;
                        continue;
                    }
                    if (fixed_share && key != SDL_SCANCODE_A && key != SDL_SCANCODE_M) continue;
                    if (key == SDL_SCANCODE_V) {
                        g_state.view_only = !g_state.view_only;
                        xdeskLinuxSetViewOnly(g_state.view_only);
                        interaction->hint_index = 2; // Discard launch hints for the previous input policy.
                        set_mouse_lock(win, &interaction->cur_lock, interaction->mouse_mode == 1 || (interaction->mouse_mode == 0 && targets->want_lock));
                        refresh_window_title(win, targets->view_hover ? (g_state.view_only ? resume_hint : enable_view_hint) : NULL);
                        interaction->needs_redraw = 1;
                        continue;
                    }
                    if (key == SDL_SCANCODE_L) {
                        if (!g_state.view_only && (mod & KMOD_SHIFT)) {
                            interaction->mouse_mode = 0;
                            set_mouse_lock(win, &interaction->cur_lock, targets->want_lock);
                            xdeskLinuxOnMouseMode(interaction->mouse_mode);
                        } else if (!g_state.view_only) {
                            int old_lock = interaction->cur_lock;
                            set_mouse_lock(win, &interaction->cur_lock, !interaction->cur_lock);
                            if (old_lock != interaction->cur_lock) {
                                interaction->mouse_mode = interaction->cur_lock ? 1 : 2;
                                xdeskLinuxOnMouseMode(interaction->mouse_mode);
                            }
                        }
                        continue;
                    }
                    if (key >= SDL_SCANCODE_1 && key <= SDL_SCANCODE_3) {
                        static char *const qualities[] = {"eco", "balanced", "original"};
                        xdeskLinuxOnPrefs(qualities[key - SDL_SCANCODE_1], 0);
                        continue;
                    }
                    if (key >= SDL_SCANCODE_4 && key <= SDL_SCANCODE_6) {
                        if (!g_state.view_only) xdeskLinuxOpenTool(key - SDL_SCANCODE_4);
                        continue;
                    }
                    // SDL's number-row scancodes run from 1 to 9, then 0.
                    if (key >= SDL_SCANCODE_7 && key <= SDL_SCANCODE_0) {
                        static const int fps_caps[] = {60, 120, 144, 30};
                        xdeskLinuxOnPrefs((char *)"", fps_caps[key - SDL_SCANCODE_7]);
                        continue;
                    }
                    if (key == SDL_SCANCODE_C) {
                        xdeskLinuxToggleChroma();
                        continue;
                    }
                    if (key == SDL_SCANCODE_M && (mod & KMOD_SHIFT)) {
                        if (targets->management_tab >= 0) xdeskLinuxManageDisplay(0);
                        continue;
                    }
                    if (key == SDL_SCANCODE_D) {
                        xdeskLinuxNextDisplay();
                        continue;
                    }
                    if (key == SDL_SCANCODE_A) {
                        g_state.audio_enabled = !g_state.audio_enabled;
                        xdeskLinuxOnAudio(g_state.audio_enabled);
                        continue;
                    }
                }
                interaction->local_keys[key] = 0;
                if ((mod & KMOD_CTRL) && key == SDL_SCANCODE_V) sync_local_clipboard();
            }
            uint16_t vk = xdesk_linux_scancode_to_vk(ev.key.keysym.scancode);
            int is_mod = (vk == 0x10 || vk == 0x11 || vk == 0x12 || vk == 0x5B || vk == 0x5C);
            if (vk > 0 && (!is_repeat || (down && !is_mod))) {
                xdeskLinuxOnKey((int)vk, down);
            }
        }
    }
    return handled;
}

static void destroy_retired_texture(DmaAPI *dma, LinuxRetiredTexture *retired) {
    dma->destroy_fence(dma->display, retired->fence);
    SDL_DestroyTexture(retired->texture);
    av_frame_free(&retired->surface);
}

static void drain_retired_textures(LinuxVideoTexture *video) {
    video->dma.finish();
    for (int i = 0; i < video->retired_count; i++)
        destroy_retired_texture(&video->dma, &video->retired[i]);
    video->retired_count = 0;
}

static void reap_retired_textures(LinuxVideoTexture *video) {
    DmaAPI *dma = &video->dma;
    int complete = 0;
    while (complete < video->retired_count) {
        LinuxRetiredTexture *retired = &video->retired[complete];
        EGLint status = dma->wait_fence(dma->display, retired->fence, 0, 0);
        if (status == EGL_TIMEOUT_EXPIRED_KHR) {
            // SDL wakes immediately on new frames. Back off while the desktop is still.
            if (video->retire_delay_ms < 64) video->retire_delay_ms *= 2;
            break;
        }
        if (status != EGL_CONDITION_SATISFIED_KHR) {
            dma->create_fence = NULL;
            fprintf(stderr, "[viewer/linux] EGL fence wait failed, using synchronous DMA-BUF retirement\n");
            dma->finish();
            while (complete < video->retired_count)
                destroy_retired_texture(dma, &video->retired[complete++]);
            break;
        }
        destroy_retired_texture(dma, retired);
        video->retire_delay_ms = 4;
        complete++;
    }
    if (complete) {
        video->retired_count -= complete;
        memmove(video->retired, video->retired + complete,
                video->retired_count * sizeof(*video->retired));
    }
}

static void release_video_texture(SDL_Renderer *ren, LinuxVideoTexture *video, int retiring) {
    if (video->surface) {
        SDL_RenderFlush(ren);
        DmaAPI *dma = &video->dma;
        if (retiring && dma->create_fence && video->retired_count < DMA_RETIRE_LIMIT) {
            EGLSyncKHR fence = dma->create_fence(dma->display, EGL_SYNC_FENCE_KHR, NULL);
            if (fence != EGL_NO_SYNC_KHR) {
                // Submit the fence even if no further frames arrive.
                dma->flush();
                video->retire_delay_ms = 4;
                video->retired[video->retired_count++] = (LinuxRetiredTexture){
                    .texture = video->texture, .surface = video->surface, .fence = fence,
                };
                video->texture = NULL;
                video->surface = NULL;
                return;
            }
            dma->create_fence = NULL;
            fprintf(stderr, "[viewer/linux] EGL fence creation failed, using synchronous DMA-BUF retirement\n");
        }
        // Keep the decoder surface alive until the last GPU read, even on fallback.
        drain_retired_textures(video);
    }
    if (video->texture) SDL_DestroyTexture(video->texture);
    video->texture = NULL;
    av_frame_free(&video->surface);
}

// The caller holds g_state.mu while reading the decoder's video planes.
static uint64_t upload_video_frame(SDL_Renderer *ren, LinuxVideoTexture *video) {
    uint64_t frame_owner = 0;
    if (g_state.frame_ready && g_state.frame_owner != atomic_load(&g_state.q_owner)) {
        g_state.frame_ready = 0;
    }
    if (g_state.frame_ready && g_state.frame_w > 0 && g_state.frame_h > 0) {
        if (g_state.mapped_nv12 && g_state.mapped_nv12->format == AV_PIX_FMT_VAAPI) {
            AVFrame *src = g_state.mapped_nv12;
            SDL_Texture *next = atomic_load(&g_state.dma_enabled) ? dma_import(&video->dma, ren, src) : NULL;
            if (next) {
                if (!video->surface) fprintf(stderr, "[viewer/linux] VAAPI DMA-BUF import active\n");
                release_video_texture(ren, video, 1);
                video->texture = next;
                video->surface = src;
                video->width = src->width;
                video->height = src->height;
                video->format = 3;
                g_state.mapped_nv12 = NULL;
                g_state.frame_ready = 0;
                return g_state.frame_owner;
            }
            atomic_store(&g_state.dma_enabled, 0);
            fprintf(stderr, "[viewer/linux] DMA-BUF import failed, using NV12 upload\n");
            AVFrame *cpu = av_frame_alloc();
            int valid = cpu && av_hwframe_transfer_data(cpu, src, 0) >= 0 &&
                cpu->format == AV_PIX_FMT_NV12 && cpu->width == src->width && cpu->height == src->height;
            if (valid && xdesk_linux_full709(src)) {
                valid = xdesk_linux_store_full709(cpu);
                av_frame_free(&cpu);
            }
            av_frame_free(&g_state.mapped_nv12);
            if (!valid) {
                av_frame_free(&cpu);
                g_state.frame_ready = 0;
                return 0;
            }
            g_state.mapped_nv12 = cpu;
        }
        // SDL2 has a process-wide conversion mode. Change it only on the render
        // thread, before creating or updating a texture (some backends cache it).
        int yuv = g_state.frame_is_nv12 != 2;
        if (yuv) SDL_SetYUVConversionMode(g_state.frame_yuv_mode);
        if (!video->texture || video->width != g_state.frame_w || video->height != g_state.frame_h ||
            video->format != g_state.frame_is_nv12 || (yuv && video->yuv_mode != g_state.frame_yuv_mode)) {
            release_video_texture(ren, video, 1);
            Uint32 fmt = g_state.frame_is_nv12 == 2 ? SDL_PIXELFORMAT_RGBA32 : (g_state.frame_is_nv12 == 1 ? SDL_PIXELFORMAT_NV12 : SDL_PIXELFORMAT_IYUV);
            video->texture = SDL_CreateTexture(ren, fmt, SDL_TEXTUREACCESS_STREAMING, g_state.frame_w, g_state.frame_h);
            video->width = g_state.frame_w;
            video->height = g_state.frame_h;
            video->format = g_state.frame_is_nv12;
            video->yuv_mode = g_state.frame_yuv_mode;
        }
        if (video->texture) {
            int uploaded;
            if (g_state.mapped_nv12) {
                const AVFrame *mapped = g_state.mapped_nv12;
                uploaded = SDL_UpdateNVTexture(video->texture, NULL, mapped->data[0], mapped->linesize[0],
                                                mapped->data[1], mapped->linesize[1]);
            } else if (g_state.frame_is_nv12 == 2) {
                uploaded = SDL_UpdateTexture(video->texture, NULL, g_state.plane_y, g_state.stride_y);
            } else if (g_state.frame_is_nv12 == 1) {
                uploaded = SDL_UpdateNVTexture(video->texture, NULL, g_state.plane_y, g_state.stride_y, g_state.plane_u, g_state.stride_u);
            } else {
                uploaded = SDL_UpdateYUVTexture(video->texture, NULL, g_state.plane_y, g_state.stride_y, g_state.plane_u, g_state.stride_u, g_state.plane_v, g_state.stride_v);
            }
            if (uploaded == 0) frame_owner = g_state.frame_owner;
        }
        g_state.frame_ready = 0;
    }
    av_frame_free(&g_state.mapped_nv12);
    return frame_owner;
}

static int draw_video_frame(SDL_Renderer *ren, const LinuxVideoTexture *video, int rot,
    int out_w, int out_h, int ww, int wh, SDL_Rect *video_rect, int *screenshot) {
    SDL_Rect dst;
    compute_video_rect(out_w, out_h, video->width, video->height, rot, &dst);
    // Rendering uses drawable pixels. SDL mouse events and warps use window units.
    if (out_w > 0 && out_h > 0) {
        video_rect->x = (dst.x * ww + out_w / 2) / out_w;
        video_rect->y = (dst.y * wh + out_h / 2) / out_h;
        video_rect->w = ((dst.x + dst.w) * ww + out_w / 2) / out_w - video_rect->x;
        video_rect->h = ((dst.y + dst.h) * wh + out_h / 2) / out_h - video_rect->y;
    }
    SDL_Rect rdst = dst;
    if (rot == 90 || rot == 270) {
        // SDL_RenderCopyEx rotates around center; swap dst dimensions before rotation
        int cx = dst.x + dst.w / 2;
        int cy = dst.y + dst.h / 2;
        rdst = (SDL_Rect){cx - dst.h / 2, cy - dst.w / 2, dst.h, dst.w};
    }
    int rendered = SDL_RenderCopyEx(ren, video->texture, NULL, &rdst, (double)rot, NULL, SDL_FLIP_NONE);
    if (*screenshot) {
        // Read only the rotated video, before drawing any local HUD.
        xdeskLinuxScreenshot(rendered == 0 ? ren : NULL, dst.x, dst.y, dst.w, dst.h);
        *screenshot = 0;
    }
    return rendered;
}

void xdesk_linux_run(const char *title, int clipboard_enabled, int audio_enabled, const char *tools_hint, const char *controls_hint, int view_only, const char *view_label, const char *enable_view_hint, const char *resume_hint, const uint8_t *view_pixels) {
    pthread_mutex_lock(&g_state.mu);
    if (close_requested) {
        pthread_mutex_unlock(&g_state.mu);
        return;
    }
    g_state.running = 1;
    const int fixed_share = view_only == 2;
    g_state.view_only = view_only != 0;
    g_state.view_label = view_label;
    g_state.clipboard_enabled = clipboard_enabled != 0;
    g_state.audio_enabled = audio_enabled != 0;
    g_state.win_w = 1280;
    g_state.win_h = 800;
    if (title) {
        snprintf(g_state.base_title, sizeof(g_state.base_title), "%s", title);
    }
    pthread_mutex_unlock(&g_state.mu);

    SDL_SetHint(SDL_HINT_RENDER_SCALE_QUALITY, "1");
    SDL_SetHint(SDL_HINT_MOUSE_RELATIVE_MODE_WARP, "0");
    int gp_ready = 1;
    if (SDL_Init(SDL_INIT_VIDEO | SDL_INIT_AUDIO | SDL_INIT_GAMECONTROLLER) != 0) {
        gp_ready = 0;
        if (SDL_Init(SDL_INIT_VIDEO | SDL_INIT_AUDIO) != 0) {
            fprintf(stderr, "[viewer/linux] SDL_Init failed: %s\n", SDL_GetError());
            return;
        }
    }
    LinuxGamepadSlot gp_slots[4];
    memset(gp_slots, 0, sizeof(gp_slots));
    if (gp_ready) {
        int njoy = SDL_NumJoysticks();
        for (int i = 0; i < njoy; i++) {
            linux_gamepad_try_open(gp_slots, i);
        }
    }
    uint32_t last_gp_poll_ms = 0;

    SDL_Window *win = create_viewer_window();
    if (!win) {
        SDL_Quit();
        return;
    }

    const char *dma_env = getenv("XDESK_LINUX_DMABUF");
    int want_dma = dma_env && !strcmp(dma_env, "1");
    SDL_Renderer *ren = NULL;
    if (want_dma) {
        for (int i = 0; i < SDL_GetNumRenderDrivers(); ++i) {
            SDL_RendererInfo info;
            if (!SDL_GetRenderDriverInfo(i, &info) && !strcmp(info.name, "opengles2")) {
                ren = SDL_CreateRenderer(win, i, SDL_RENDERER_ACCELERATED);
                break;
            }
        }
    }
    if (!ren) ren = SDL_CreateRenderer(win, -1, SDL_RENDERER_ACCELERATED);
    if (!ren) {
        ren = SDL_CreateRenderer(win, -1, SDL_RENDERER_SOFTWARE);
    }
    if (!ren) {
        SDL_DestroyWindow(win);
        SDL_Quit();
        return;
    }

    Uint32 event_type = SDL_RegisterEvents(1);
    pthread_mutex_lock(&wake_mu);
    wake_event = event_type == (Uint32)-1 ? 0 : event_type;
    pthread_mutex_unlock(&wake_mu);
    LinuxVideoTexture video = {.format = -1};
    atomic_store(&g_state.dma_enabled, want_dma && dma_init(&video.dma, ren));
    if (want_dma && !atomic_load(&g_state.dma_enabled))
        fprintf(stderr, "[viewer/linux] DMA-BUF unavailable in this renderer, using texture upload\n");
    start_viewer_audio();

    g_decode_started = (pthread_create(&g_decode_thread, NULL, xdesk_linux_decode_worker, NULL) == 0);


    SDL_Texture *tabs_tex = NULL;
    SDL_Texture *view_textures[4] = {0};
    int has_view_button = !fixed_share;
    const int tw = XD_VIEW_W * 2, th = XD_VIEW_H * 2;
    for (int i = 0; i < 4; i++) {
        view_textures[i] = SDL_CreateTexture(ren, SDL_PIXELFORMAT_RGBA32, SDL_TEXTUREACCESS_STATIC, tw, th);
        if (!view_textures[i] ||
            SDL_UpdateTexture(view_textures[i], NULL, view_pixels + i * tw * th * 4, tw * 4) != 0 ||
            SDL_SetTextureBlendMode(view_textures[i], SDL_BLENDMODE_BLEND) != 0) {
            has_view_button = 0;
        }
    }
    int tab_count = 0, active_tab = -1, management_tab = -1, tabs_visible = 0;
    uint32_t tab_edge_since = 0;
    uint32_t tab_ids[XD_TAB_MAX];
    SDL_Texture *metrics_tex = NULL;
    int metrics_tw = 0, metrics_th = 0;
    SDL_Cursor *active_cursor = NULL;
    const char *saved_mouse_mode = getenv("XDESK_SMART_MOUSE");
    LinuxInteraction interaction = {0};
    interaction.mouse_mode = saved_mouse_mode && strcmp(saved_mouse_mode, "relative") == 0 ? 1 :
        saved_mouse_mode && strcmp(saved_mouse_mode, "absolute") == 0 ? 2 : 0;
    interaction.cursor_visible = 1;
    interaction.aligned_cursor = (SDL_Point){-1, -1};
    interaction.hint_index = tools_hint ? 0 : 1;
    SDL_Rect video_rect = {0};
    set_mouse_lock(win, &interaction.cur_lock, interaction.mouse_mode == 1);
    int view_button_visible = has_view_button && g_state.view_only;
    int view_hover = 0;
    XDeskPanelMotion metrics_motion = {0};
    int metrics_visible = 0;
    SDL_Texture *stream_hint = NULL;
    uint32_t stream_hint_started = 0;
    // One pass after the first presentation. Connection messages always take priority.
    const char *hints[] = {tools_hint, controls_hint, NULL};
    int presented = 0;
    int hint_was_active = 0;
    uint32_t hint_elapsed = 0, last_tick = 0;
    const int reduce_motion = SDL_GetHintBoolean("XDESK_REDUCE_MOTION", SDL_FALSE);

    SDL_Event pending_event;
    int has_pending_event = 0;
    int last_rotation = 0;
    xdeskLinuxDisplaysReady();
    while (1) {
        reap_retired_textures(&video);
        pthread_mutex_lock(&g_state.mu);
        if (g_state.stream_hint_dirty) {
            g_state.stream_hint_dirty = 0;
            if (!stream_hint) {
                stream_hint = SDL_CreateTexture(ren, SDL_PIXELFORMAT_RGBA32, SDL_TEXTUREACCESS_STATIC, XD_HINT_W, XD_HINT_H);
            }
            if (stream_hint) {
                SDL_UpdateTexture(stream_hint, NULL, g_state.stream_hint_rgba, XD_HINT_W * 4);
                SDL_SetTextureBlendMode(stream_hint, SDL_BLENDMODE_BLEND);
                stream_hint_started = SDL_GetTicks();
                interaction.stream_hint_visible = 1;
                interaction.needs_redraw = 1;
            }
        }
        if (g_state.tabs_dirty) {
            g_state.tabs_dirty = 0;
            tab_count = g_state.tab_count;
            active_tab = g_state.tab_active;
            management_tab = g_state.tab_management;
            memcpy(tab_ids, g_state.tab_ids, sizeof(tab_ids));
            if (tabs_tex) SDL_DestroyTexture(tabs_tex);
            tabs_tex = NULL;
            if (tab_count > 1 || management_tab >= 0) {
                int width = tab_count * XD_TAB_W;
                tabs_tex = SDL_CreateTexture(ren, SDL_PIXELFORMAT_RGBA32, SDL_TEXTUREACCESS_STATIC, width, XD_TAB_H);
                if (tabs_tex) {
                    SDL_UpdateTexture(tabs_tex, NULL, g_state.tab_pixels, width * 4);
                    SDL_SetTextureBlendMode(tabs_tex, SDL_BLENDMODE_BLEND);
                    SDL_SetTextureAlphaMod(tabs_tex, 236);
                }
            }
            interaction.needs_redraw = 1;
        }
        int run = g_state.running;
        int dirty_title = g_state.title_dirty;
        int has_status = g_state.status_text[0] != 0;
        int dirty_clip = g_state.has_pending_clip;
        int dirty_cursor = g_state.cursor_dirty;
        int dirty_cursor_img = g_state.cursor_img_dirty;
        uint8_t *c_rgba = NULL;
        int c_w = 0, c_h = 0, c_hx = 0, c_hy = 0;
        int dirty_lock = g_state.lock_dirty;
        int want_lock = g_state.want_lock;
        int unlock_x = g_state.unlock_x, unlock_y = g_state.unlock_y;
        char clip_buf[65536];
        char shape_buf[32];
        if (dirty_clip) {
            memcpy(clip_buf, g_state.pending_clip, sizeof(clip_buf));
            g_state.has_pending_clip = 0;
        }
        if (dirty_cursor) {
            memcpy(shape_buf, g_state.cursor_shape, sizeof(shape_buf));
            g_state.cursor_dirty = 0;
        }
        if (dirty_cursor_img && g_state.cursor_rgba && g_state.cursor_w > 0 && g_state.cursor_h > 0) {
            size_t csz = (size_t)g_state.cursor_w * (size_t)g_state.cursor_h * 4;
            c_rgba = (uint8_t *)malloc(csz);
            if (c_rgba) {
                memcpy(c_rgba, g_state.cursor_rgba, csz);
                c_w = g_state.cursor_w;
                c_h = g_state.cursor_h;
                c_hx = g_state.cursor_hot_x;
                c_hy = g_state.cursor_hot_y;
            }
            g_state.cursor_img_dirty = 0;
        }
        if (dirty_lock) {
            g_state.lock_dirty = 0;
        }
        pthread_mutex_unlock(&g_state.mu);

        if (!run) {
            free(c_rgba);
            break;
        }
        int hint_active = presented && hints[interaction.hint_index] &&
            !has_status && !g_state.fullscreen && !(SDL_GetWindowFlags(win) & SDL_WINDOW_MINIMIZED);
        if (presented && hints[interaction.hint_index]) {
            uint32_t tick = SDL_GetTicks();
            if (hint_active && hint_was_active) {
                hint_elapsed += tick - last_tick;
                if (hint_elapsed >= 6000) {
                    ++interaction.hint_index;
                    hint_elapsed = 0;
                    dirty_title = 1;
                }
            }
            last_tick = tick;
        }
        hint_was_active = hint_active;
        if (dirty_clip && g_state.clipboard_enabled && !g_state.view_only) {
            SDL_SetClipboardText(clip_buf);
        }
        int ww, wh, mouse_x, mouse_y;
        if (dirty_lock) SDL_PumpEvents();
        SDL_GetWindowSize(win, &ww, &wh);
        if (dirty_lock && interaction.mouse_mode == 0 && interaction.cur_lock != want_lock) {
            int was_locked = interaction.cur_lock;
            set_mouse_lock(win, &interaction.cur_lock, want_lock);
            interaction.aligned_cursor.x = -1;
            int dx, dy;
            if (was_locked && !interaction.cur_lock && mouse_focused_on_video(win) &&
                xdeskViewerCursorPoint(unlock_x, unlock_y, video_rect.w, video_rect.h, &dx, &dy)) {
                SDL_Point pt = {video_rect.x + dx, video_rect.y + dy};
                if (pt.x >= 0 && pt.x < ww && pt.y >= 0 && pt.y < wh) {
                    interaction.aligned_cursor = pt;
                    SDL_WarpMouseInWindow(win, pt.x, pt.y);
                }
            }
        }
        uint32_t stream_hint_elapsed = SDL_GetTicks() - stream_hint_started;
        if (interaction.stream_hint_visible && stream_hint_elapsed >= 8000) {
            interaction.stream_hint_visible = 0;
            interaction.needs_redraw = 1;
        } else if (interaction.stream_hint_visible && !reduce_motion && stream_hint_elapsed > 7800) {
            interaction.needs_redraw = 1;
        }
        int hint_w = SDL_min(XD_HINT_W, ww - 24);
        SDL_Rect hint_rect = {(ww - hint_w) / 2, wh - XD_HINT_H - 14, hint_w, XD_HINT_H};
        uint32_t mouse_buttons = SDL_GetMouseState(&mouse_x, &mouse_y);
        int mouse_focused = SDL_GetMouseFocus() == win;
        SDL_Rect view_button = {ww - XD_VIEW_W - 6, 4, XD_VIEW_W, XD_VIEW_H};
        int show_view_button = has_view_button && (g_state.view_only ||
            (!interaction.cur_lock && mouse_focused && mouse_x >= ww - 48 && mouse_y >= 0 && mouse_y < 36));
        if (show_view_button != view_button_visible) {
            view_button_visible = show_view_button;
            interaction.needs_redraw = 1;
        }
        int tab_width = tab_count ? SDL_min(XD_TAB_W, ww / tab_count) : 0;
        int tab_left = (ww - tab_width * tab_count) / 2;
        // Reveal only after dwelling at the edge. Ordinary title-bar clicks and drags
        // must still reach the host, even directly underneath the hidden strip.
        int can_show = tabs_tex && !interaction.cur_lock && tab_width > 0 && wh > 0 &&
            mouse_focused && mouse_y >= 0;
        int show_tabs = can_show && tabs_visible && mouse_y < 45;
        if (can_show && !tabs_visible && mouse_y < 4 && !mouse_buttons) {
            uint32_t tick = SDL_GetTicks();
            if (!tab_edge_since) tab_edge_since = tick;
            show_tabs = tick - tab_edge_since >= 150;
        } else {
            tab_edge_since = 0;
        }
        if (show_tabs != tabs_visible) { tabs_visible = show_tabs; interaction.needs_redraw = 1; }
        SDL_Point pointer = {mouse_x, mouse_y};
        int hover = view_button_visible && mouse_focused && SDL_PointInRect(&pointer, &view_button);
        if (hover != view_hover) {
            view_hover = hover;
            dirty_title = 1;
            interaction.needs_redraw = 1;
        }
        if (dirty_title) {
            const char *hint = view_hover ? (g_state.view_only ? resume_hint : enable_view_hint)
                : (presented ? hints[interaction.hint_index] : NULL);
            refresh_window_title(win, hint);
        }
        // Keep remote updates cached while the pointer is over a local control.
        SDL_Cursor *next_cursor = NULL;
        if (c_rgba) {
            SDL_Surface *surface = SDL_CreateRGBSurfaceWithFormatFrom(
                c_rgba, c_w, c_h, 32, c_w * 4, SDL_PIXELFORMAT_RGBA32
            );
            if (surface) {
                next_cursor = SDL_CreateColorCursor(surface, c_hx, c_hy);
                SDL_FreeSurface(surface);
            }
        } else if (dirty_cursor) {
            next_cursor = SDL_CreateSystemCursor(sdl_cursor_for_shape(shape_buf));
        }
        free(c_rgba);

        SDL_Rect tabs = {tab_left, 0, tab_width * tab_count, XD_TAB_H};
        int hint_hover = !interaction.cur_lock && interaction.stream_hint_visible && SDL_PointInRect(&pointer, &hint_rect);
        int local_controls = view_hover || hint_hover || (tabs_visible && SDL_PointInRect(&pointer, &tabs));
        SDL_Cursor *remote_cursor = next_cursor ? next_cursor : active_cursor;
        SDL_Cursor *display_cursor = mouse_focused && !local_controls && remote_cursor
            ? remote_cursor : SDL_GetDefaultCursor();
        if (!interaction.cur_lock && display_cursor != SDL_GetCursor()) SDL_SetCursor(display_cursor);
        if (next_cursor) {
            if (active_cursor) SDL_FreeCursor(active_cursor);
            active_cursor = next_cursor;
        }
        if (interaction.remote_cursor_in_video && SDL_AtomicGet(&restore_pointer)) {
            interaction.remote_cursor_in_video = 0;
            SDL_AtomicSet(&restore_pointer, 0);
        }
        int show_cursor = (!g_state.view_only && !interaction.remote_cursor_in_video) || local_controls || !mouse_focused;
        if (show_cursor != interaction.cursor_visible) {
            SDL_ShowCursor(show_cursor ? SDL_ENABLE : SDL_DISABLE);
            interaction.cursor_visible = show_cursor;
        }
        const LinuxEventTargets targets = {
            .video_rect = video_rect,
            .hint_rect = hint_rect,
            .view_button = view_button,
            .view_button_visible = view_button_visible,
            .view_hover = view_hover,
            .tabs_visible = tabs_visible,
            .tab_left = tab_left,
            .tab_width = tab_width,
            .tab_count = tab_count,
            .management_tab = management_tab,
            .active_tab = active_tab,
            .tab_ids = tab_ids,
            .local_controls = local_controls,
            .want_lock = want_lock,
        };
        int handled = process_window_events(win, gp_ready ? gp_slots : NULL, fixed_share,
            &targets, &interaction, enable_view_hint, resume_hint,
            has_pending_event ? &pending_event : NULL);
        has_pending_event = 0;
        int gamepad_polling = 0;
        if (gp_ready) {
            uint32_t now_ms = SDL_GetTicks();
            int gamepad_active = !g_state.view_only && SDL_GetKeyboardFocus() == win;
            for (int i = 0; i < 4; ++i) {
                if (gamepad_active && gp_slots[i].ctrl) gamepad_polling = 1;
            }
            if (!gamepad_active) {
                for (int i = 0; i < 4; i++) gp_slots[i].has_last = 0;
            } else if (now_ms - last_gp_poll_ms >= 8) {
                last_gp_poll_ms = now_ms;
                linux_gamepad_poll(gp_slots);
            }
            int rd[4] = {0, 0, 0, 0};
            uint8_t rl[4] = {0, 0, 0, 0};
            uint8_t rs[4] = {0, 0, 0, 0};
            pthread_mutex_lock(&g_state.mu);
            for (int i = 0; i < 4; i++) {
                if (g_state.rumble_dirty[i]) {
                    rd[i] = 1;
                    rl[i] = g_state.rumble_large[i];
                    rs[i] = g_state.rumble_small[i];
                    g_state.rumble_dirty[i] = 0;
                }
            }
            pthread_mutex_unlock(&g_state.mu);
            for (int i = 0; i < 4; i++) {
                if (rd[i] && gp_slots[i].ctrl) {
                    if (!gamepad_active) rl[i] = rs[i] = 0;
                    SDL_GameControllerRumble(gp_slots[i].ctrl, (Uint16)rl[i] * 257, (Uint16)rs[i] * 257, 800);
                }
            }
        }

        pthread_mutex_lock(&g_state.mu);
        uint64_t frame_owner = upload_video_frame(ren, &video);
        int rot = g_state.rotation;
        if (rot != last_rotation) {
            last_rotation = rot;
            interaction.needs_redraw = 1;
        }
        int cur_win_w = g_state.win_w;
        int cur_win_h = g_state.win_h;
        int show_metrics = g_state.show_metrics;
        if (show_metrics && g_state.metrics_dirty && g_state.metrics_rgba && g_state.metrics_w > 0 && g_state.metrics_h > 0) {
            if (!metrics_tex || metrics_tw != g_state.metrics_w || metrics_th != g_state.metrics_h) {
                if (metrics_tex) SDL_DestroyTexture(metrics_tex);
                metrics_tex = SDL_CreateTexture(ren, SDL_PIXELFORMAT_RGBA32, SDL_TEXTUREACCESS_STREAMING, g_state.metrics_w, g_state.metrics_h);
                if (metrics_tex) {
                    SDL_SetTextureBlendMode(metrics_tex, SDL_BLENDMODE_BLEND);
                }
                metrics_tw = g_state.metrics_w;
                metrics_th = g_state.metrics_h;
            }
            if (metrics_tex) {
                SDL_UpdateTexture(metrics_tex, NULL, g_state.metrics_rgba, metrics_tw * 4);
                interaction.needs_redraw = 1;
            }
            g_state.metrics_dirty = 0;
        }
        pthread_mutex_unlock(&g_state.mu);

        int metrics_ready = show_metrics && metrics_tex && metrics_tw > 0 && metrics_th > 0;
        uint32_t now = SDL_GetTicks();
        if (metrics_ready && !metrics_visible) {
            metrics_motion = (XDeskPanelMotion){now, now, !reduce_motion};
            interaction.needs_redraw = 1;
        }
        metrics_visible = metrics_ready;
        float progress = metrics_ready ? xdesk_panel_progress(&metrics_motion, now, &interaction.needs_redraw) : 1;
        if (interaction.screenshot && !video.texture) {
            xdeskLinuxScreenshot(NULL, 0, 0, 0, 0);
            interaction.screenshot = 0;
        }
        if ((frame_owner || interaction.needs_redraw) && video.texture) {
            interaction.needs_redraw = 0;
            int out_w = 0, out_h = 0;
            SDL_GetRendererOutputSize(ren, &out_w, &out_h);
            SDL_SetRenderDrawColor(ren, 9, 9, 11, 255);
            SDL_RenderClear(ren);
            int rendered = draw_video_frame(ren, &video, rot, out_w, out_h, ww, wh,
                &video_rect, &interaction.screenshot);
            if (metrics_ready) {
                double sx = (cur_win_w > 0 && out_w > cur_win_w) ? ((double)out_w / (double)cur_win_w) : 1.0;
                double sy = (cur_win_h > 0 && out_h > cur_win_h) ? ((double)out_h / (double)cur_win_h) : 1.0;
                SDL_Rect mrc = {
                    (int)(14.0 * sx),
                    (int)(14.0 * sy),
                    (int)((double)metrics_tw * sx),
                    (int)((double)metrics_th * sy),
                };
                if (progress < 1) {
                    float scale = XD_PANEL_SCALE + (1 - XD_PANEL_SCALE) * progress;
                    mrc.y += (int)(XD_OFFSET * sy * (1 - progress));
                    mrc.w = (int)(mrc.w * scale);
                    mrc.h = (int)(mrc.h * scale);
                }
                SDL_SetTextureAlphaMod(metrics_tex, (Uint8)(255 * progress));
                SDL_RenderCopy(ren, metrics_tex, NULL, &mrc);
            }
            if (tabs_visible && ww > 0 && wh > 0) {
                SDL_Rect bar = {tab_left * out_w / ww, 0, tab_width * tab_count * out_w / ww, XD_TAB_H * out_h / wh};
                SDL_RenderCopy(ren, tabs_tex, NULL, &bar);
            }
            if (view_button_visible && ww > 0 && wh > 0) {
                SDL_Rect vr = {view_button.x * out_w / ww, view_button.y * out_h / wh,
                    view_button.w * out_w / ww, view_button.h * out_h / wh};
                SDL_Texture *button = view_textures[g_state.view_only * 2 + view_hover];
                if (button) SDL_RenderCopy(ren, button, NULL, &vr);
            }
            if (interaction.stream_hint_visible && hint_w > 0 && ww > 0 && wh > 0) {
                SDL_Rect dst_hint = {hint_rect.x * out_w / ww, hint_rect.y * out_h / wh,
                    hint_rect.w * out_w / ww, hint_rect.h * out_h / wh};
                if (!reduce_motion && stream_hint_elapsed > 7800) {
                    SDL_SetTextureAlphaMod(stream_hint, (Uint8)(255 * (8000 - stream_hint_elapsed) / 200));
                }
                SDL_RenderCopy(ren, stream_hint, NULL, &dst_hint);
            }
            SDL_RenderPresent(ren);
            if (frame_owner && rendered == 0 && frame_owner == atomic_load(&g_state.q_owner)) {
                xdeskLinuxPresented(frame_owner);
                if (!presented) {
                    presented = 1;
                    hint_was_active = !has_status && !g_state.fullscreen &&
                        !(SDL_GetWindowFlags(win) & SDL_WINDOW_MINIMIZED);
                    last_tick = SDL_GetTicks();
                    refresh_window_title(win, view_hover ? (g_state.view_only ? resume_hint : enable_view_hint) : hints[interaction.hint_index]);
                }
            }
        }
        // A processed event may have changed input policy or queued UI work.
        if (handled || frame_owner) continue;
        int timeout = wake_event ? -1 : 32;
        if (video.retired_count) limit_wait(&timeout, video.retire_delay_ms);
        if (gamepad_polling) limit_wait(&timeout, 8);
        if (metrics_visible && metrics_motion.running) limit_wait(&timeout, 16);
        if (tab_edge_since && !tabs_visible) {
            uint32_t elapsed = SDL_GetTicks() - tab_edge_since;
            limit_wait(&timeout, elapsed < 150 ? 150 - elapsed : 0);
        }
        if (hint_active && hints[interaction.hint_index]) limit_wait(&timeout, 6000 - hint_elapsed);
        if (interaction.stream_hint_visible) {
            uint32_t elapsed = SDL_GetTicks() - stream_hint_started;
            if (elapsed >= 8000) limit_wait(&timeout, 0);
            else if (reduce_motion) limit_wait(&timeout, 8000 - elapsed);
            else limit_wait(&timeout, elapsed < 7800 ? 7800 - elapsed : 16);
        }
        has_pending_event = timeout < 0 ? SDL_WaitEvent(&pending_event)
            : SDL_WaitEventTimeout(&pending_event, timeout);
    }

    pthread_mutex_lock(&wake_mu);
    wake_event = 0;
    pthread_mutex_unlock(&wake_mu);
    if (!g_state.fullscreen) {
        int sx = 0, sy = 0, sw = 0, sh = 0;
        SDL_GetWindowPosition(win, &sx, &sy);
        SDL_GetWindowSize(win, &sw, &sh);
        int maxed = (SDL_GetWindowFlags(win) & SDL_WINDOW_MAXIMIZED) ? 1 : 0;
        if (sw >= 760 && sh >= 460) {
            xdeskLinuxSaveWindowState(sx, sy, sw, sh, maxed);
        }
    }

    set_mouse_lock(win, &interaction.cur_lock, 0);
    // Shutdown worker thread & SDL resources
    pthread_mutex_lock(&g_state.q_mu);
    g_state.q_stop = 1;
    pthread_cond_broadcast(&g_state.q_cond);
    pthread_mutex_unlock(&g_state.q_mu);
    if (g_decode_started) {
        pthread_join(g_decode_thread, NULL);
        g_decode_started = 0;
    }
    for (int i = 0; i < LINUX_FRAME_Q_CAP; i++) {
        free(g_state.q[i].data);
        g_state.q[i].data = NULL;
    }
    pthread_mutex_lock(&g_state.mu);
    g_state.closed = 1;
    av_frame_free(&g_state.mapped_nv12);
    free(g_state.plane_y);
    free(g_state.plane_u);
    free(g_state.plane_v);
    free(g_state.metrics_rgba);
    free(g_state.cursor_rgba);
    pthread_mutex_unlock(&g_state.mu);

    pthread_mutex_lock(&g_state.audio_mu);
    if (g_state.audio_dev != 0) {
        SDL_CloseAudioDevice(g_state.audio_dev);
        g_state.audio_dev = 0;
    }
    pthread_mutex_unlock(&g_state.audio_mu);

    if (active_cursor) SDL_FreeCursor(active_cursor);
    if (tabs_tex) SDL_DestroyTexture(tabs_tex);
    if (metrics_tex) SDL_DestroyTexture(metrics_tex);
    if (stream_hint) SDL_DestroyTexture(stream_hint);
    for (int i = 0; i < 4; i++) if (view_textures[i]) SDL_DestroyTexture(view_textures[i]);
    release_video_texture(ren, &video, 0);
    if (video.retired_count) drain_retired_textures(&video);
    if (video.dma.lib) SDL_UnloadObject(video.dma.lib);
    for (int i = 0; i < 4; i++) {
        if (gp_slots[i].ctrl) {
            SDL_GameControllerRumble(gp_slots[i].ctrl, 0, 0, 0);
            SDL_GameControllerClose(gp_slots[i].ctrl);
            gp_slots[i].ctrl = NULL;
        }
    }
    SDL_DestroyRenderer(ren);
    SDL_DestroyWindow(win);
    SDL_Quit();
    xdeskLinuxOnWindowClosed();
}

void xdesk_linux_pcm(const int16_t *samples, int frames) {
    pthread_mutex_lock(&g_state.audio_mu);
    SDL_AudioDeviceID dev = g_state.audio_dev;
    if (dev != 0) {
        if (!samples || frames <= 0) {
            SDL_ClearQueuedAudio(dev);
        } else {
            // Keep queued audio under ~120ms to avoid drift.
            if (SDL_GetQueuedAudioSize(dev) > 23040) {
                SDL_ClearQueuedAudio(dev);
            }
            SDL_QueueAudio(dev, samples, (Uint32)(frames * 2 * (int)sizeof(int16_t)));
        }
    }
    pthread_mutex_unlock(&g_state.audio_mu);
}

void xdesk_linux_set_status(const char *status_text, const char *stats_text) {
    pthread_mutex_lock(&g_state.mu);
    if (status_text != NULL) {
        snprintf(g_state.status_text, sizeof(g_state.status_text), "%s", status_text);
        g_state.title_dirty = 1;
    }
    if (stats_text != NULL) {
        snprintf(g_state.stats_text, sizeof(g_state.stats_text), "%s", stats_text);
        g_state.title_dirty = 1;
    }
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

int xdesk_linux_pick_display_menu(const char *title, const char *message, const char *const *labels, int count, const char *cancel, int dark) {
    enum { MENU_MAX = 12 };
    if (count < 1 || count > MENU_MAX) return -1;
    SDL_MessageBoxButtonData buttons[MENU_MAX + 1];
    for (int i = 0; i < count; i++) {
        buttons[i] = (SDL_MessageBoxButtonData){0, i, labels[i]};
    }
    buttons[count] = (SDL_MessageBoxButtonData){SDL_MESSAGEBOX_BUTTON_ESCAPEKEY_DEFAULT, -1, cancel};
    // Use the same Zinc surfaces as the desktop shell where SDL supports custom colors.
    const SDL_MessageBoxColorScheme light_scheme = {.colors = {
        {255,255,255}, {9,9,11}, {228,228,231}, {244,244,245}, {212,212,216}
    }};
    const SDL_MessageBoxColorScheme dark_scheme = {.colors = {
        {24,24,27}, {250,250,250}, {63,63,70}, {39,39,42}, {82,82,91}
    }};
    SDL_MessageBoxData box = {
        .colorScheme = dark ? &dark_scheme : &light_scheme,
        .flags = SDL_MESSAGEBOX_INFORMATION,
        .window = SDL_GetKeyboardFocus(),
        .title = title,
        .message = message,
        .numbuttons = count + 1,
        .buttons = buttons,
    };
    int choice = -1;
    return SDL_ShowMessageBox(&box, &choice) == 0 ? choice : -2;
}

void xdesk_linux_tabs(const uint8_t *pixels, const uint32_t *ids, int count, int active, int management) {
    if (count < 0 || count > XD_TAB_MAX) return;
    pthread_mutex_lock(&g_state.mu);
    g_state.tab_count = count;
    g_state.tab_active = active;
    g_state.tab_management = management;
    if (count) {
        memcpy(g_state.tab_ids, ids, count * sizeof(*ids));
        memcpy(g_state.tab_pixels, pixels, count * XD_TAB_W * XD_TAB_H * 4);
    }
    g_state.tabs_dirty = 1;
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

void xdesk_linux_set_display(const char *name) {
    pthread_mutex_lock(&g_state.mu);
    snprintf(g_state.display_name, sizeof(g_state.display_name), "%s", name ? name : "");
    g_state.title_dirty = 1;
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

void xdesk_linux_set_clipboard(const char *text) {
    if (!text || !text[0]) return;
    pthread_mutex_lock(&g_state.mu);
    SDL_utf8strlcpy(g_state.pending_clip, text, sizeof(g_state.pending_clip));
    g_state.has_pending_clip = 1;
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

void xdesk_linux_set_cursor_shape(const char *shape) {
    pthread_mutex_lock(&g_state.mu);
    snprintf(g_state.cursor_shape, sizeof(g_state.cursor_shape), "%s", shape ? shape : "default");
    g_state.cursor_dirty = 1;
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

void xdesk_linux_set_cursor_image(const uint8_t *rgba, int w, int h, int hot_x, int hot_y) {
    if (!rgba || w <= 0 || h <= 0 || w > 128 || h > 128) return;
    size_t sz = (size_t)w * (size_t)h * 4;
    pthread_mutex_lock(&g_state.mu);
    uint8_t *buf = g_state.closed ? NULL : (uint8_t *)realloc(g_state.cursor_rgba, sz);
    if (buf) {
        memcpy(buf, rgba, sz);
        g_state.cursor_rgba = buf;
        g_state.cursor_w = w;
        g_state.cursor_h = h;
        g_state.cursor_hot_x = hot_x;
        g_state.cursor_hot_y = hot_y;
        g_state.cursor_img_dirty = 1;
    }
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

void xdesk_linux_set_cursor_lock(int locked, int x, int y) {
    pthread_mutex_lock(&g_state.mu);
    g_state.want_lock = locked != 0;
    g_state.unlock_x = x;
    g_state.unlock_y = y;
    g_state.lock_dirty = 1;
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

void xdesk_linux_set_rotation(int degrees) {
    int norm = ((degrees % 360) + 360) % 360;
    if (norm != 90 && norm != 180 && norm != 270) norm = 0;
    pthread_mutex_lock(&g_state.mu);
    g_state.rotation = norm;
    pthread_mutex_unlock(&g_state.mu);
    xdesk_linux_wake();
}

#endif
