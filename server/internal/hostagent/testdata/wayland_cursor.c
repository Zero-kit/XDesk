// Synthetic SPA cursor metadata only. Do not connect to a PipeWire daemon.
#include "cursor_wayland_linux.c"
#include <assert.h>

int main(void) {
    struct xdesk_cursor_watch watch = {0};
    struct xdesk_cursor_info *out = &watch.latest.info;
    out->width = 1920; out->height = 1080;
    struct {
        struct spa_meta_cursor cursor;
        struct spa_meta_bitmap bitmap;
        uint8_t pixels[8];
    } data = {
        .cursor = {.id = 1, .position = {960, 540},
                   .bitmap_offset = sizeof(struct spa_meta_cursor)},
        .bitmap = {.format = SPA_VIDEO_FORMAT_BGRA, .size = {2, 1},
                   .stride = 8, .offset = sizeof(struct spa_meta_bitmap)},
        .pixels = {0x56,0x34,0x12,0xff,0x10,0x20,0x30,0x00}
    };
    read_metadata(&watch, NULL, 0);
    assert(out->kind == XD_CURSOR_PENDING);
    for (size_t len=0; len<sizeof(data); ++len) {
        read_metadata(&watch, &data, len);
        assert(out->kind == XD_CURSOR_PENDING || out->kind == XD_POINTER_VISIBLE);
    }
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_POINTER_BITMAP && out->x == 960 && out->y == 540);
    assert(out->w == 2 && out->h == 1 && watch.latest.rgba[0] == 0x12 && watch.latest.rgba[2] == 0x56);
    uint32_t rev = out->revision;
    data.cursor.position.x++;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->revision == rev && out->x == 961);
    data.cursor.hotspot.x = 1;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->hot_x == 1 && out->revision != rev);

    data.pixels[3] = 0;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_POINTER_TRANSPARENT);
    data.cursor.bitmap_offset = 0;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_POINTER_TRANSPARENT);
    data.cursor.id = 0;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_NO_POINTER);
    data.cursor.id = 2;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_POINTER_VISIBLE);
    data.cursor.bitmap_offset = UINT32_MAX;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_POINTER_VISIBLE);
    data.cursor.bitmap_offset = sizeof(data.cursor);
    data.bitmap.offset = UINT32_MAX;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_POINTER_VISIBLE);
    struct spa_meta_bitmap saved = data.bitmap;
    data.bitmap = (struct spa_meta_bitmap){0};
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_POINTER_VISIBLE);
    watch.mutter = true;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_POINTER_HIDDEN);
    watch.mutter = false;
    data.bitmap = saved;
    data.bitmap.offset = 0;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_POINTER_HIDDEN);
    data.cursor.position.x = 1920;
    read_metadata(&watch, &data, sizeof(data));
    assert(out->kind == XD_NO_POINTER);
    stream_state(&watch, PW_STREAM_STATE_STREAMING, PW_STREAM_STATE_PAUSED, NULL);
    assert(out->kind == XD_CURSOR_PENDING);
    stream_state(&watch, PW_STREAM_STATE_PAUSED, PW_STREAM_STATE_UNCONNECTED, NULL);
    assert(out->kind == XD_CURSOR_FAILED);
    return 0;
}
