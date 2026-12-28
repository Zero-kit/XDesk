#ifndef XDESK_VIEWER_UI_DARWIN_H
#define XDESK_VIEWER_UI_DARWIN_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

extern void xdeskMetricsVisible(int on);

void xdesk_viewer_set_initial_window(int x, int y, int w, int h, int has_pos, int maximized);
extern void xdeskViewerSaveWindowState(int x, int y, int w, int h, int maximized);
void xdesk_viewer_refresh_theme(int theme);
void xdesk_viewer_run(const char *title, const char *clipboard_labels, int audio_enabled, int theme);
int xdesk_played_audio(void);
void xdesk_viewer_pcm(const int16_t *samples, int frames);
extern int xdeskViewerCycleDisplay(void);
extern void xdeskViewerOpenDisplay(uint32_t id);
extern void xdeskViewerSelectDisplay(uint32_t id);
extern void xdeskViewerStopViewing(uint32_t id);
extern void xdeskViewerDisplayCommand(int command,uint32_t id,int width,int height,int hz);
extern void xdeskViewerOnAudio(int on);
extern void xdeskViewerOnRemoteCursor(int on);
extern int xdeskViewerIsViewOnly(void);
extern void xdeskViewerSetViewOnly(int on);
extern void xdeskViewerOnChroma444(int on);
void xdesk_viewer_stream_state(const char *quality,int fps,int bitrate,const char *pipeline);
void xdesk_viewer_display(const char *name);
void xdesk_viewer_set_max_fps(int max_fps);
void xdesk_viewer_set_clipboard(const char *text);
void xdesk_viewer_set_clipboard_image(const uint8_t *png, int len);
extern int xdeskViewerOnClipboard(char *text);
extern int xdeskViewerOnClipboardImage(uint8_t *png, int len);
enum { XDeskClipOff, XDeskClipText, XDeskClipRich };
extern int xdeskViewerClipboardMode(void);
extern void xdeskViewerSetClipboardMode(int mode);
void xdesk_viewer_set_metrics_text(const char *text);
enum { XDeskAVC, XDeskHEVC, XDeskHDR10, XDeskAV1 };
int xdesk_av1_supported(void);
int xdesk_hdr10_supported(void);
extern void xdeskViewerOnDecoderUnavailable(uint64_t owner, int format);
void xdesk_viewer_enqueue_frame(uint64_t owner, int independent, const uint8_t *data, int len, int format, const uint8_t *config, int configLen, int width, int height);
void xdesk_viewer_set_status(const char *status_text, const char *stats_text);
void xdesk_viewer_restore_pointer(void);
void xdesk_viewer_set_cursor_shape(const char *shape);
void xdesk_viewer_set_cursor_image(const char *png_base64, int hot_x, int hot_y);
void xdesk_viewer_set_cursor_lock(int locked, int x, int y);
extern int xdeskViewerCursorPoint(int x, int y, int width, int height, int *px, int *py);
extern void xdeskViewerResetMouseMotion(void);
void xdesk_viewer_set_rotation(int degrees);

extern void xdeskViewerOnMouseMove(double nx, double ny);
extern void xdeskViewerOnMouseRel(int dx, int dy);
extern void xdeskViewerOnMouseButton(int btn, int down, double nx, double ny);
extern void xdeskViewerOnMouseButtonRel(int btn, int down);
extern void xdeskViewerOnWheelXY(int dx, int dy);
extern void xdeskViewerOnKey(int vk, int down);
extern void xdeskViewerInputFocus(int focused);
extern void xdeskViewerOnPrefs(char *quality, int fps);
extern void xdeskViewerOnMouseMode(int mode);
extern void xdeskViewerOnTransportMode(char *mode);
void xdesk_viewer_set_transport_mode(const char *mode);
extern void xdeskViewerOnShortcut(char *combo);
extern char *xdeskViewerRemoteShortcuts(void);
extern void xdeskViewerHidden(int hidden);
extern void xdeskViewerPresented(uint64_t owner);
extern void xdeskViewerOnAV1Backlog(uint64_t owner);
extern void xdeskViewerOnRequestKeyframe(uint64_t owner);
extern void xdeskViewerOnWindowClosed(void);
extern void xdeskViewerOnDropFile(char *path);
extern void xdeskViewerRefreshStream(void);
extern int xdeskViewerSetPrivacyBlackout(int on);
extern int xdeskViewerPrivacyEnabled(void);
extern int xdeskViewerChroma444(void);
extern int xdeskViewerFixedShare(void);
extern void xdeskViewerSetCmdCtrlSwap(int on);
extern void xdeskViewerNotifyStatus(char *msg);
void xdesk_viewer_show_stream_hint(void);
extern void xdeskViewerPowerAction(char *action);

#ifdef __cplusplus
}
#endif

#endif
