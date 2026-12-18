#ifndef XDESK_CLIPBOARD_DARWIN_H
#define XDESK_CLIPBOARD_DARWIN_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

// Returns the current NSPasteboard.generalPasteboard changeCount.
long xdesk_mac_clipboard_change_count(void);

// Reads UTF-8 text from the general pasteboard. Caller must free() the returned buffer.
// Returns NULL if no string is present.
char *xdesk_mac_clipboard_read_text(void);

// Writes UTF-8 text to the general pasteboard.
void xdesk_mac_clipboard_write_text(const char *utf8);

// Reads a PNG image from the general pasteboard (converting TIFF if needed).
// Returns NULL if no image is available or if the PNG exceeds max_bytes.
// Caller must free() the returned buffer.
uint8_t *xdesk_mac_clipboard_read_png(int max_bytes, int *out_len);

// Writes PNG bytes to the general pasteboard. Returns 1 on success, 0 on failure.
int xdesk_mac_clipboard_write_png(const uint8_t *data, int len);

#ifdef __cplusplus
}
#endif

#endif
