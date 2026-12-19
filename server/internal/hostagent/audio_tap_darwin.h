#ifndef XDESK_AUDIO_TAP_DARWIN_H
#define XDESK_AUDIO_TAP_DARWIN_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

// Exported from Go (audio_tap_darwin.go)
extern void xdeskOnTapAudioPCM(uint64_t handle, void *data, int length);

// Returns 1 if Core Audio Process Tap (macOS 14.2+) is available at runtime, 0 otherwise.
int xdesk_mac_coreaudio_tap_supported(void);

// Starts an independent Core Audio Process Tap capturing all system audio as 48kHz stereo S16LE.
// Returns 0 on success, non-zero OSStatus / error code on failure.
int xdesk_mac_coreaudio_tap_start(uint64_t handle);
void xdesk_mac_coreaudio_tap_stop(uint64_t handle);

#ifdef __cplusplus
}
#endif

#endif
