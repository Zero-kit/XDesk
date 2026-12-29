#ifndef XDESK_HOSTAGENT_CURSOR_DARWIN_H
#define XDESK_HOSTAGENT_CURSOR_DARWIN_H

#include <stdint.h>

static inline uint8_t xdesk_cursor_straight_channel(uint8_t channel, uint8_t alpha) {
    if (alpha == 0) return 0;
    uint32_t value = (uint32_t)channel * 255 / alpha;
    return value > 255 ? 255 : (uint8_t)value;
}

// Returns the system cursor change seed via CGSGetCurrentCursorSeed, or -1 if unavailable.
int32_t xdesk_mac_cursor_seed(void);

// Captures the current system cursor bitmap as straight-alpha RGBA8888 bytes.
// Caller must free() the returned buffer. Returns NULL if unavailable.
uint8_t *xdesk_mac_capture_cursor_rgba(int *out_w, int *out_h, int *out_hot_x, int *out_hot_y);

#endif
