#ifndef XDESK_VIEWER_UI_DARWIN_H
#define XDESK_VIEWER_UI_DARWIN_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

void xdesk_viewer_run(const char *title);
void xdesk_viewer_enqueue_frame(const uint8_t *data, int len, int is_hevc);
void xdesk_viewer_set_status(const char *status_text, const char *stats_text);
void xdesk_viewer_set_cursor_shape(const char *shape);
void xdesk_viewer_set_rotation(int degrees);
void xdesk_viewer_stop(void);

extern void xdeskViewerOnMouseMove(double nx, double ny);
extern void xdeskViewerOnMouseButton(int btn, int down, double nx, double ny);
extern void xdeskViewerOnWheel(int delta);
extern void xdeskViewerOnKey(int vk, int down);
extern void xdeskViewerOnPrefs(char *quality, int fps);
extern void xdeskViewerOnShortcut(char *combo);
extern void xdeskViewerOnRequestKeyframe(void);
extern void xdeskViewerOnWindowClosed(void);

#ifdef __cplusplus
}
#endif

#endif
