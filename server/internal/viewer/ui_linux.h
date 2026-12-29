#ifndef XDESK_VIEWER_UI_LINUX_H
#define XDESK_VIEWER_UI_LINUX_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

extern void xdeskMetricsVisible(int on);

void xdesk_linux_set_icon(const uint8_t *rgba, int w, int h);
void xdesk_linux_set_initial_window(int x, int y, int w, int h, int has_pos, int maximized);
void xdesk_linux_set_metrics_rgba(const uint8_t *rgba, int w, int h);
#define XD_HINT_W 392
#define XD_HINT_H 36
void xdesk_linux_set_stream_hint(const uint8_t *rgba);
#define XD_VIEW_W 34
#define XD_VIEW_H 26

void xdesk_linux_run(const char *title, int clipboard_enabled, int audio_enabled, const char *transport_mode, const char *tools_hint, const char *controls_hint, int view_only, const char *view_label, const char *enable_view_hint, const char *resume_hint, const uint8_t *view_pixels);
void xdesk_linux_close(void);
enum { XD_CODEC_H264, XD_CODEC_HEVC, XD_CODEC_AV1 };
int xdesk_linux_supports_av1(void);
// -1 means a delta was dropped and a refresh is needed. A positive result
// counts queued frames superseded by a newer keyframe on the same route.
int xdesk_linux_enqueue_frame(const uint8_t *data, int len, int format, int keyframe, uint64_t owner);
void xdesk_linux_pcm(const int16_t *samples, int frames);
void xdesk_linux_set_status(const char *status_text, const char *stats_text);
enum { XD_MENU_CLIPBOARD = 1, XD_MENU_REMOTE_CURSOR = 2, XD_MENU_SCREENSHOT = 4 };
extern int xdeskLinuxSessionMenu(void);
extern void xdeskLinuxScreenshot(void *renderer, int x, int y, int width, int height);
void xdesk_linux_restore_pointer(void);
enum { XD_TAB_MAX = 32, XD_TAB_W = 52, XD_TAB_H = 30 };
void xdesk_linux_tabs(const uint8_t *pixels, const uint32_t *ids, int count, int active, int management);
extern void xdeskLinuxSelectDisplay(uint32_t id);
extern void xdeskLinuxDisplaysReady(void);
extern void xdeskLinuxManageDisplay(uint32_t id);
int xdesk_linux_pick_display_menu(const char *title, const char *message, const char *const *labels, int count, const char *cancel, int dark);
void xdesk_linux_set_display(const char *name);
void xdesk_linux_set_clipboard(const char *text);
void xdesk_linux_set_cursor_shape(const char *shape);
void xdesk_linux_set_cursor_image(const uint8_t *rgba, int w, int h, int hot_x, int hot_y);
void xdesk_linux_set_cursor_lock(int locked, int x, int y);
extern int xdeskViewerCursorPoint(int x, int y, int width, int height, int *px, int *py);
extern void xdeskViewerResetMouseMotion(void);
void xdesk_linux_set_rotation(int degrees);
void xdesk_linux_gamepad_rumble(int index, uint8_t large, uint8_t small);
extern void xdeskLinuxDetachGamepad(int index);

extern void xdeskLinuxOnMouseMove(double nx, double ny);
extern void xdeskLinuxOnMouseRel(int dx, int dy);
extern void xdeskLinuxOnMouseButton(int btn, int down, double nx, double ny);
extern void xdeskLinuxOnMouseButtonRel(int btn, int down);
extern void xdeskLinuxOnWheel(int dx, int dy);
extern void xdeskLinuxSetViewOnly(int on);
extern void xdeskLinuxOnKey(int vk, int down);
extern void xdeskLinuxOnGamepad(int index, uint16_t buttons, uint8_t lt, uint8_t rt, int16_t lx, int16_t ly, int16_t rx, int16_t ry);
extern int  xdeskLinuxOnClipboard(char *text);
extern void xdeskLinuxOnPrefs(char *quality, int fps);
extern void xdeskLinuxOnMouseMode(int mode);
extern void xdeskLinuxSyncClipboardImage(void);
extern void xdeskLinuxToggleChroma(void);
extern void xdeskLinuxOnTransportMode(char *mode);
extern void xdeskLinuxOpenTool(int index);
extern void xdeskLinuxNextDisplay(void);
extern void xdeskLinuxOnAudio(int on);
extern void xdeskLinuxResetInput(void);
extern void xdeskLinuxHidden(int hidden);
extern void xdeskLinuxPresented(uint64_t owner);
extern void xdeskLinuxOnRequestKeyframe(uint64_t owner);
extern void xdeskLinuxOnDecoderUnavailable(uint64_t owner, int avc444);
extern void xdeskLinuxOnWindowClosed(void);
extern void xdeskLinuxSaveWindowState(int x, int y, int w, int h, int maximized);
extern void xdeskLinuxOnDropFile(char *path);

#ifdef __cplusplus
}
#endif

#endif
