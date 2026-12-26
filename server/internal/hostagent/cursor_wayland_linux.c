//go:build linux && !android && cgo

#include "cursor_wayland_linux.h"
#include <dlfcn.h>
#include <fcntl.h>
#include <pthread.h>
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <pipewire/pipewire.h>
#include <spa/param/video/format-utils.h>

// X11 must start even on systems without a PipeWire runtime. Use the
// installed headers for ABI checking, but resolve the library once and
// only after the portal grants a restricted stream.
#define PW_CURSOR_API(F) \
    F(pw_context_connect_fd) \
    F(pw_context_destroy) \
    F(pw_context_new) \
    F(pw_core_disconnect) \
    F(pw_init) \
    F(pw_properties_new) \
    F(pw_stream_add_listener) \
    F(pw_stream_connect) \
    F(pw_stream_dequeue_buffer) \
    F(pw_stream_destroy) \
    F(pw_stream_new) \
    F(pw_stream_queue_buffer) \
    F(pw_stream_update_params) \
    F(pw_thread_loop_destroy) \
    F(pw_thread_loop_get_loop) \
    F(pw_thread_loop_lock) \
    F(pw_thread_loop_new) \
    F(pw_thread_loop_start) \
    F(pw_thread_loop_stop) \
    F(pw_thread_loop_unlock)
struct cursor_api {
#define FIELD(name) __typeof__(&name) name;
    PW_CURSOR_API(FIELD)
#undef FIELD
};
static struct cursor_api api;
static pthread_once_t initialized = PTHREAD_ONCE_INIT;
static void init_pipewire(void) {
    void *lib = dlopen("libpipewire-0.3.so.0", RTLD_NOW | RTLD_LOCAL);
    if (!lib) return;
    struct cursor_api resolved;
#define LOAD(name) if (!(resolved.name = (__typeof__(&name))dlsym(lib,#name))) { dlclose(lib); return; }
    PW_CURSOR_API(LOAD)
#undef LOAD
    // The process shares one library and one pw_init across concurrent
    // sessions. The loop, context and restricted connection are per grant.
    resolved.pw_init(NULL, NULL);
    api = resolved;
}
#undef PW_CURSOR_API

struct xdesk_cursor_watch {
    struct pw_thread_loop *loop;
    struct pw_context *context;
    struct pw_core *core;
    struct pw_stream *stream;
    struct spa_hook listener;
    bool started, mutter;
    uint32_t id;
    struct xdesk_cursor_sample latest;
};

static void reset_pointer(struct xdesk_cursor_watch *w) {
    w->latest.info.kind = XD_NO_POINTER;
    w->id = 0;
}

// Cursor and bitmap offsets are relative to different headers. Validate
// both before accessing pixels. Never touch the video planes.
static void read_metadata(struct xdesk_cursor_watch *w, const void *data, size_t size) {
    struct xdesk_cursor_info *out = &w->latest.info;
    if (!data || size < sizeof(struct spa_meta_cursor)) {
        reset_pointer(w);
        out->kind = XD_CURSOR_PENDING;
        return;
    }
    struct spa_meta_cursor cursor;
    memcpy(&cursor, data, sizeof(cursor));
    if (!cursor.id || cursor.position.x < 0 || cursor.position.y < 0 ||
        cursor.position.x >= out->width || cursor.position.y >= out->height) {
        // Compositors also use id=0 when the pointer is on another output.
        // This is not evidence of a hidden pointer or a game lock.
        reset_pointer(w);
        return;
    }
    out->x = cursor.position.x;
    out->y = cursor.position.y;
    if (w->id != cursor.id) {
        w->id = cursor.id;
        out->kind = XD_POINTER_VISIBLE;
    }
    if (!cursor.bitmap_offset) return; // position only, keep the previous sprite
    if (cursor.bitmap_offset < sizeof(cursor) || cursor.bitmap_offset > size ||
        size - cursor.bitmap_offset < sizeof(struct spa_meta_bitmap)) return;
    const uint8_t *bitmap = (const uint8_t *)data + cursor.bitmap_offset;
    size -= cursor.bitmap_offset;
    struct spa_meta_bitmap b;
    memcpy(&b, bitmap, sizeof(b));
    // Format zero normally means no new sprite. Mutter specifically
    // emits an all-zero bitmap header when its cursor sprite disappears.
    if (!b.format) {
        if (w->mutter && !b.offset && !b.size.width && !b.size.height && !b.stride)
            out->kind = XD_POINTER_HIDDEN;
        return;
    }
    out->kind = XD_POINTER_VISIBLE;
    if (b.offset == 0) {
        out->kind = XD_POINTER_HIDDEN;
        return;
    }
    if (b.format != SPA_VIDEO_FORMAT_RGBA && b.format != SPA_VIDEO_FORMAT_BGRA) return;
    if (!b.size.width || !b.size.height || b.size.width > 384 || b.size.height > 384 ||
        b.stride < (int32_t)(4 * b.size.width) || b.offset < sizeof(b) || b.offset > size ||
        (uint64_t)(b.size.height - 1) * b.stride + b.size.width * 4 > size - b.offset) return;

    bool small = b.size.width <= XDESK_CURSOR_LIMIT && b.size.height <= XDESK_CURSOR_LIMIT &&
                 cursor.hotspot.x >= 0 && cursor.hotspot.y >= 0 &&
                 cursor.hotspot.x < (int32_t)b.size.width && cursor.hotspot.y < (int32_t)b.size.height;
    bool visible = false;
    bool changed = out->w != (int32_t)b.size.width || out->h != (int32_t)b.size.height ||
                   out->hot_x != cursor.hotspot.x || out->hot_y != cursor.hotspot.y;
    for (uint32_t row = 0; row < b.size.height; ++row) {
        const uint8_t *src = bitmap + b.offset + (size_t)b.stride * row;
        for (uint32_t col = 0; col < b.size.width; ++col, src += 4) {
            if (src[3]) visible = true;
            if (!small) {
                if (visible) return;
                continue;
            }
            int r = b.format == SPA_VIDEO_FORMAT_BGRA ? 2 : 0;
            uint8_t *dst = w->latest.rgba + 4 * (row * b.size.width + col);
            if (dst[0] != src[r] || dst[1] != src[1] || dst[2] != src[2-r] || dst[3] != src[3]) {
                dst[0] = src[r]; dst[1] = src[1]; dst[2] = src[2-r]; dst[3] = src[3];
                changed = true;
            }
        }
    }
    if (changed) ++out->revision;
    if (!visible) {
        out->kind = XD_POINTER_TRANSPARENT;
        return;
    }
    out->hot_x = cursor.hotspot.x;
    out->hot_y = cursor.hotspot.y;
    out->w = b.size.width;
    out->h = b.size.height;
    out->kind = XD_POINTER_BITMAP;
}

static void process_buffers(void *userdata) {
    struct xdesk_cursor_watch *w = userdata;
    struct pw_buffer *buf;
    while ((buf = api.pw_stream_dequeue_buffer(w->stream))) {
        struct spa_meta *meta = spa_buffer_find_meta(buf->buffer, SPA_META_Cursor);
        read_metadata(w, meta ? meta->data : NULL, meta ? meta->size : 0);
        api.pw_stream_queue_buffer(w->stream, buf);
    }
}

static void format_changed(void *userdata, uint32_t id, const struct spa_pod *param) {
    if (id != SPA_PARAM_Format) return;
    struct xdesk_cursor_watch *w = userdata;
    struct spa_video_info_raw fmt = {0};
    reset_pointer(w);
    w->latest.info.kind = XD_CURSOR_PENDING;
    if (!param || spa_format_video_raw_parse(param, &fmt) < 0 ||
        !fmt.size.width || !fmt.size.height || fmt.size.width > 65535 || fmt.size.height > 65535) return;
    // PipeWire positions use buffer pixels. Portal absolute input uses
    // logical desktop units, so normalize in the negotiated pixel space.
    w->latest.info.width = fmt.size.width;
    w->latest.info.height = fmt.size.height;
    uint8_t storage[256];
    struct spa_pod_builder b = SPA_POD_BUILDER_INIT(storage, sizeof(storage));
    const int header = sizeof(struct spa_meta_cursor) + sizeof(struct spa_meta_bitmap);
    const struct spa_pod *meta = spa_pod_builder_add_object(&b,
        SPA_TYPE_OBJECT_ParamMeta, SPA_PARAM_Meta,
        SPA_PARAM_META_type, SPA_POD_Id(SPA_META_Cursor),
        SPA_PARAM_META_size, SPA_POD_CHOICE_RANGE_Int(header + 384*384*4,
            (int)sizeof(struct spa_meta_cursor), header + 384*384*4));
    api.pw_stream_update_params(w->stream, &meta, 1);
}

static void stream_state(void *userdata, enum pw_stream_state old, enum pw_stream_state state, const char *error) {
    if (state == PW_STREAM_STATE_STREAMING) return;
    struct xdesk_cursor_watch *w = userdata;
    reset_pointer(w);
    w->latest.info.kind = (state == PW_STREAM_STATE_ERROR || state == PW_STREAM_STATE_UNCONNECTED)
        ? XD_CURSOR_FAILED : XD_CURSOR_PENDING;
}

static const struct pw_stream_events events = {
    PW_VERSION_STREAM_EVENTS,
    .state_changed = stream_state,
    .param_changed = format_changed,
    .process = process_buffers,
};


struct xdesk_cursor_watch *xdesk_cursor_open(int fd, uint32_t node, int mutter) {
    if (fd < 0 || !node || node == PW_ID_ANY) return NULL;
    pthread_once(&initialized, init_pipewire);
    if (!api.pw_init) return NULL;
    struct xdesk_cursor_watch *w = calloc(1, sizeof(*w));
    if (!w) return NULL;
    w->mutter = mutter != 0;
    w->latest.info.kind = XD_CURSOR_PENDING;
    w->loop = api.pw_thread_loop_new("xdesk-cursor", NULL);
    if (!w->loop) goto fail;
    w->context = api.pw_context_new(api.pw_thread_loop_get_loop(w->loop), NULL, 0);
    if (!w->context) goto fail;
    int owned_fd = fcntl(fd, F_DUPFD_CLOEXEC, 3);
    if (owned_fd < 0) goto fail;
    // pw_context_connect_fd owns this descriptor even on error. No call
    // to pw_context_connect or discovery of other nodes is permitted here.
    w->core = api.pw_context_connect_fd(w->context, owned_fd, NULL, 0);
    if (!w->core) goto fail;
    struct pw_properties *props = api.pw_properties_new(
        PW_KEY_MEDIA_TYPE, "Video", PW_KEY_MEDIA_CATEGORY, "Capture",
        PW_KEY_MEDIA_ROLE, "Screen", NULL);
    if (!props) goto fail;
    w->stream = api.pw_stream_new(w->core, "XDesk authorized cursor", props);
    if (!w->stream) goto fail;
    api.pw_stream_add_listener(w->stream, &w->listener, &events, w);

    // Match the active source without requesting pixel conversion, mapped
    // frame data, a second frame rate or a new desktop capture.
    uint8_t storage[256];
    struct spa_pod_builder b = SPA_POD_BUILDER_INIT(storage, sizeof(storage));
    const struct spa_pod *format = spa_pod_builder_add_object(&b,
        SPA_TYPE_OBJECT_Format, SPA_PARAM_EnumFormat,
        SPA_FORMAT_mediaType, SPA_POD_Id(SPA_MEDIA_TYPE_video),
        SPA_FORMAT_mediaSubtype, SPA_POD_Id(SPA_MEDIA_SUBTYPE_raw));
    if (api.pw_stream_connect(w->stream, PW_DIRECTION_INPUT, node,
            PW_STREAM_FLAG_AUTOCONNECT | PW_STREAM_FLAG_DONT_RECONNECT | PW_STREAM_FLAG_NO_CONVERT,
            &format, 1) < 0) goto fail;
    if (api.pw_thread_loop_start(w->loop) < 0) goto fail;
    w->started = true;
    return w;
fail:
    xdesk_cursor_close(w);
    return NULL;
}

void xdesk_cursor_read(struct xdesk_cursor_watch *w, struct xdesk_cursor_sample *out) {
    // No RT process callback: all writers are serialized by this loop.
    if (!w || !out) return;
    api.pw_thread_loop_lock(w->loop);
    const struct xdesk_cursor_info *info = &w->latest.info;
    if (info->kind == XD_POINTER_BITMAP && out->info.revision != info->revision) {
        memcpy(out->rgba, w->latest.rgba, (size_t)info->w * info->h * 4);
    }
    // Keep the revision of the last *copied* bitmap through other states.
    uint32_t copied = out->info.revision;
    out->info = *info;
    if (info->kind != XD_POINTER_BITMAP) out->info.revision = copied;
    api.pw_thread_loop_unlock(w->loop);
}

void xdesk_cursor_close(struct xdesk_cursor_watch *w) {
    if (!w) return;
    if (w->started) api.pw_thread_loop_stop(w->loop);
    if (w->stream) api.pw_stream_destroy(w->stream);
    if (w->core) api.pw_core_disconnect(w->core);
    if (w->context) api.pw_context_destroy(w->context);
    if (w->loop) api.pw_thread_loop_destroy(w->loop);
    free(w);
}
