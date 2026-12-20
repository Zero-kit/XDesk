#ifndef XDESK_HOSTAGENT_CURSOR_DARWIN_H
#define XDESK_HOSTAGENT_CURSOR_DARWIN_H

#include <stdint.h>

// Returns the system cursor change seed via CGSGetCurrentCursorSeed, or -1 if unavailable.
int32_t xdesk_mac_cursor_seed(void);

// Captures the current system cursor bitmap as straight-alpha RGBA8888 bytes.
// Caller must free() the returned buffer. Returns NULL if unavailable.
uint8_t *xdesk_mac_capture_cursor_rgba(int *out_w, int *out_h, int *out_hot_x, int *out_hot_y);

#endif
