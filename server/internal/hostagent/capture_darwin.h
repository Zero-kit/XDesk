#ifndef XDESK_CAPTURE_DARWIN_H
#define XDESK_CAPTURE_DARWIN_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct {
    uint32_t id;
    int width;
    int height;
    int refresh_rate;
    int is_main;
    int is_virtual;
    char name[64];
} XDeskDisplayInfo;

// Exported from Go (capture_darwin.go)
extern int xdeskCaptureCancelled(uint64_t handle);
extern void xdeskCaptureStopped(uint64_t handle);
extern void xdeskFreshFrame(uint64_t handle);
extern void xdeskRecordEncodeLatency(uint64_t handle, int64_t encode_us);
extern void xdeskOnEncodedH264(uint64_t handle, void *data, int length, int isKeyframe, int isHEVC);
extern void xdeskAudioFailed(uint64_t handle);
extern int xdeskHasAudioTrack(uint64_t handle);
extern int xdeskAudioWanted(uint64_t handle);
void xdesk_mac_audio_toggle(uint64_t handle, int enabled);
extern void xdeskOnAudioPCM(uint64_t handle, void *data, int length);

// Starts ScreenCaptureKit + VideoToolbox H.264/HEVC capture on display_id (0 = main display).
// Returns 0 on success, non-zero error code on failure.
int xdesk_mac_capture_start(uint64_t handle, uint32_t display_id, int fps, int bitrate_kbps, int chroma_444, int use_hevc, int max_long, int gop_seconds, int *source_long);
void xdesk_mac_capture_stop(uint64_t handle);
void xdesk_mac_capture_request_keyframe(uint64_t handle);
// Returns the accepted average bitrate in kbps, or 0 if unknown.
int xdesk_mac_capture_set_bitrate(uint64_t handle, int bitrate_kbps);
void xdesk_mac_cursor_toggle(uint64_t handle, int show);
const char *xdesk_mac_cursor_shape(void);

void xdesk_mac_gpu(char *buf, int size);
int xdesk_mac_primary_refresh_rate(void);
uint32_t xdesk_mac_virtual_display_set(int enabled, int width, int height, int refresh_hz);
void xdesk_init_display_events(void);
void xdesk_pump_display_events(void);
void xdesk_watch_displays(int enabled);
uint64_t xdesk_display_epoch(void);
int xdesk_mac_list_displays(XDeskDisplayInfo *out, int max_count);

#ifdef __cplusplus
}
#endif

#endif
