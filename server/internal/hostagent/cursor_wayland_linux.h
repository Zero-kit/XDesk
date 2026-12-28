#pragma once
#include <stdint.h>

#define XDESK_CURSOR_LIMIT 128
enum xdesk_cursor_kind {
    XD_NO_POINTER,
    XD_CURSOR_PENDING,
    XD_CURSOR_FAILED,
    XD_POINTER_VISIBLE,
    XD_POINTER_HIDDEN,
    XD_POINTER_TRANSPARENT,
    XD_POINTER_BITMAP,
};
struct xdesk_cursor_info {
    uint32_t kind, revision;
    int32_t x, y, width, height;
    int32_t hot_x, hot_y, w, h;
};
struct xdesk_cursor_sample {
    struct xdesk_cursor_info info;
    uint8_t rgba[XDESK_CURSOR_LIMIT * XDESK_CURSOR_LIMIT * 4];
};
struct xdesk_cursor_watch;
struct xdesk_cursor_watch *xdesk_cursor_open(int fd, uint32_t node, int mutter);
void xdesk_cursor_read(struct xdesk_cursor_watch *w, struct xdesk_cursor_sample *out);
void xdesk_cursor_close(struct xdesk_cursor_watch *w);
