#pragma once
#include <limits.h>
#include <drm_fourcc.h>
#include <pipewire/pipewire.h>
#include <spa/param/video/format-utils.h>
#include <va/va_drmcommon.h>
#include <va/va_vpp.h>

typedef struct {
    enum spa_video_format spa;
    uint32_t va, drm;
} PixelLayout;

// SPA uses byte order, DRM names the components of a little-endian word.
static const PixelLayout layouts[] = {
    { SPA_VIDEO_FORMAT_BGRx, VA_FOURCC_BGRX, DRM_FORMAT_XRGB8888 },
    { SPA_VIDEO_FORMAT_BGRA, VA_FOURCC_BGRA, DRM_FORMAT_ARGB8888 },
    { SPA_VIDEO_FORMAT_RGBx, VA_FOURCC_RGBX, DRM_FORMAT_XBGR8888 },
    { SPA_VIDEO_FORMAT_RGBA, VA_FOURCC_RGBA, DRM_FORMAT_ABGR8888 }
};

static const PixelLayout *layout_for(enum spa_video_format fmt) {
    for (size_t i = 0; i < SPA_N_ELEMENTS(layouts); ++i)
        if (layouts[i].spa == fmt) return &layouts[i];
    return NULL;
}

static int usable_format(const struct spa_video_info_raw *f) {
    uint32_t w = f->size.width, h = f->size.height;
    return layout_for(f->format) && w && h && w <= 8192 && h <= 8192 && !((w | h) & 1) &&
        (f->flags & SPA_VIDEO_FLAG_MODIFIER) &&
        !(f->flags & SPA_VIDEO_FLAG_MODIFIER_FIXATION_REQUIRED) &&
        (f->modifier == DRM_FORMAT_MOD_LINEAR || f->modifier == DRM_FORMAT_MOD_INVALID);
}

static const struct spa_pod *dma_offer(struct spa_pod_builder *b, enum spa_video_format fmt) {
    struct spa_pod_frame obj;
    spa_pod_builder_push_object(b, &obj, SPA_TYPE_OBJECT_Format, SPA_PARAM_EnumFormat);
    spa_pod_builder_add(b,
        SPA_FORMAT_mediaType, SPA_POD_Id(SPA_MEDIA_TYPE_video),
        SPA_FORMAT_mediaSubtype, SPA_POD_Id(SPA_MEDIA_SUBTYPE_raw),
        SPA_FORMAT_VIDEO_format, SPA_POD_Id(fmt), 0);
    // Mandatory on the consumer side. The compositor chooses an explicit
    // linear layout or its implicit layout. Never negotiate a MemFd stream.
    spa_pod_builder_prop(b, SPA_FORMAT_VIDEO_modifier, SPA_POD_PROP_FLAG_MANDATORY);
    struct spa_pod_frame choice;
    spa_pod_builder_push_choice(b, &choice, SPA_CHOICE_Enum, 0);
    spa_pod_builder_long(b, DRM_FORMAT_MOD_LINEAR);
    spa_pod_builder_long(b, DRM_FORMAT_MOD_LINEAR);
    spa_pod_builder_long(b, DRM_FORMAT_MOD_INVALID);
    spa_pod_builder_pop(b, &choice);
    return spa_pod_builder_pop(b, &obj);
}

static int describe_dma(const struct spa_video_info_raw *f, struct spa_buffer *buf,
                        uint64_t bytes, VADRMPRIMESurfaceDescriptor *out) {
    if (!usable_format(f) || !buf || buf->n_datas != 1 || !buf->datas || !bytes || bytes > UINT32_MAX)
        return 0;
    const struct spa_data *data = buf->datas;
    const struct spa_chunk *chunk = data->chunk;
    uint32_t w = f->size.width, h = f->size.height;
    if (data->type != SPA_DATA_DmaBuf || data->fd < 0 || data->fd > INT_MAX ||
        !chunk || chunk->stride < (int32_t)(4*w) ||
        (chunk->flags & (SPA_CHUNK_FLAG_CORRUPTED | SPA_CHUNK_FLAG_EMPTY))) return 0;
    const struct spa_meta_region *crop = spa_buffer_find_meta_data(buf, SPA_META_VideoCrop, sizeof(*crop));
    if (crop && spa_meta_region_is_valid(crop) && (crop->region.position.x || crop->region.position.y ||
        crop->region.size.width != w || crop->region.size.height != h)) return 0;
    const struct spa_meta_videotransform *transform = spa_buffer_find_meta_data(buf, SPA_META_VideoTransform, sizeof(*transform));
    if (transform && transform->transform != SPA_META_TRANSFORMATION_None) return 0;
    uint64_t offset = (uint64_t)data->mapoffset + chunk->offset;
    uint64_t span = (uint64_t)(h-1)*chunk->stride + 4*w;
    if (offset + span > bytes || (data->maxsize && (uint64_t)chunk->offset + span > data->maxsize) ||
        (chunk->size && chunk->size < span)) return 0;
    const PixelLayout *p = layout_for(f->format);
    *out = (VADRMPRIMESurfaceDescriptor){
        .fourcc = p->va, .width = w, .height = h, .num_objects = 1,
        .objects = {{ .fd = (int)data->fd, .size = (uint32_t)bytes, .drm_format_modifier = f->modifier }},
        .num_layers = 1, .layers = {{ .drm_format = p->drm, .num_planes = 1,
            .object_index = {0}, .offset = {(uint32_t)offset}, .pitch = {(uint32_t)chunk->stride} }}
    };
    return 1;
}
