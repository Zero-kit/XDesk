#pragma once
// Render-thread-only VAAPI -> DRM PRIME -> EGLImage -> SDL GLES2 texture.
// The decoder surface stays referenced for as long as the texture can be drawn.
#include <libavutil/hwcontext.h>
#include <libavutil/hwcontext_drm.h>
#include <EGL/egl.h>
#include <EGL/eglext.h>
#include <GLES2/gl2.h>
#include <GLES2/gl2ext.h>
#include <limits.h>

typedef struct {
    void *lib;
    EGLDisplay display;
    PFNEGLCREATEIMAGEKHRPROC create;
    PFNEGLDESTROYIMAGEKHRPROC destroy;
    PFNGLEGLIMAGETARGETTEXTURE2DOESPROC attach;
    PFNGLGETERRORPROC error;
    PFNGLFINISHPROC finish;
    PFNGLFLUSHPROC flush;
    PFNEGLCREATESYNCKHRPROC create_fence;
    PFNEGLCLIENTWAITSYNCKHRPROC wait_fence;
    PFNEGLDESTROYSYNCKHRPROC destroy_fence;
    int modifiers;
} DmaAPI;

static int dma_init(DmaAPI *api, SDL_Renderer *ren) {
    SDL_RendererInfo info;
    if (SDL_GetRendererInfo(ren, &info) || strcmp(info.name, "opengles2")) return 0;
    api->lib = SDL_LoadObject("libEGL.so.1");
    if (!api->lib) return 0;
    PFNEGLGETCURRENTDISPLAYPROC display = SDL_LoadFunction(api->lib, "eglGetCurrentDisplay");
    PFNEGLQUERYSTRINGPROC query = SDL_LoadFunction(api->lib, "eglQueryString");
    PFNEGLGETPROCADDRESSPROC lookup = SDL_LoadFunction(api->lib, "eglGetProcAddress");
    if (!display || !query || !lookup || !(api->display = display())) return 0;
    const char *ext = query(api->display, EGL_EXTENSIONS);
    if (!ext || !strstr(ext, "EGL_EXT_image_dma_buf_import") ||
        !SDL_GL_ExtensionSupported("GL_OES_EGL_image_external")) return 0;
    api->modifiers = strstr(ext, "EGL_EXT_image_dma_buf_import_modifiers") != NULL;
    api->create = (PFNEGLCREATEIMAGEKHRPROC)lookup("eglCreateImageKHR");
    api->destroy = (PFNEGLDESTROYIMAGEKHRPROC)lookup("eglDestroyImageKHR");
    api->attach = (PFNGLEGLIMAGETARGETTEXTURE2DOESPROC)lookup("glEGLImageTargetTexture2DOES");
    api->error = SDL_GL_GetProcAddress("glGetError");
    api->finish = SDL_GL_GetProcAddress("glFinish");
    const char *fences = getenv("XDESK_LINUX_DMABUF_FENCE");
    if ((!fences || strcmp(fences, "0")) && strstr(ext, "EGL_KHR_fence_sync")) {
        api->flush = SDL_GL_GetProcAddress("glFlush");
        api->create_fence = (PFNEGLCREATESYNCKHRPROC)lookup("eglCreateSyncKHR");
        api->wait_fence = (PFNEGLCLIENTWAITSYNCKHRPROC)lookup("eglClientWaitSyncKHR");
        api->destroy_fence = (PFNEGLDESTROYSYNCKHRPROC)lookup("eglDestroySyncKHR");
        if (!api->flush || !api->wait_fence || !api->destroy_fence) api->create_fence = NULL;
    }
    return api->create && api->destroy && api->attach && api->error && api->finish;
}

#define XD_FOURCC(a,b,c,d) ((a) | (b)<<8 | (c)<<16 | (d)<<24)
static int dma_attributes(const AVDRMFrameDescriptor *d, const AVFrame *f,
                          int modifiers, EGLint attrs[40]) {
    const uint32_t nv12 = XD_FOURCC('N','V','1','2');
    if (!d || d->nb_objects < 1 || d->nb_objects > AV_DRM_MAX_PLANES ||
        f->width <= 0 || f->height <= 0 || (f->width & 1) || (f->height & 1)) return 0;
    // VAAPI exports either a composed NV12 layer or separate R8 and GR88 layers.
    int split = d->nb_layers == 2 && d->layers[0].format == XD_FOURCC('R','8',' ',' ') &&
        d->layers[1].format == XD_FOURCC('G','R','8','8') &&
        d->layers[0].nb_planes == 1 && d->layers[1].nb_planes == 1;
    if (!split && !(d->nb_layers == 1 && d->layers[0].format == nv12 &&
                    d->layers[0].nb_planes == 2)) return 0;
    int n = 0;
#define ATTR(k,v) do { attrs[n++] = (k); attrs[n++] = (EGLint)(v); } while (0)
    ATTR(EGL_WIDTH, f->width);
    ATTR(EGL_HEIGHT, f->height);
    ATTR(EGL_LINUX_DRM_FOURCC_EXT, nv12);
    ATTR(EGL_YUV_COLOR_SPACE_HINT_EXT, f->colorspace == AVCOL_SPC_BT470BG ||
         f->colorspace == AVCOL_SPC_SMPTE170M ? EGL_ITU_REC601_EXT : EGL_ITU_REC709_EXT);
    ATTR(EGL_SAMPLE_RANGE_HINT_EXT, f->color_range == AVCOL_RANGE_JPEG ?
         EGL_YUV_FULL_RANGE_EXT : EGL_YUV_NARROW_RANGE_EXT);
    for (int i = 0; i < 2; i++) {
        const AVDRMPlaneDescriptor *p = &d->layers[split ? i : 0].planes[split ? 0 : i];
        if (p->object_index < 0 || p->object_index >= d->nb_objects ||
            p->offset < 0 || p->offset > INT_MAX || p->pitch < f->width || p->pitch > INT_MAX)
            return 0;
        const AVDRMObjectDescriptor *obj = &d->objects[p->object_index];
        if (obj->fd < 0 || (size_t)p->offset >= obj->size) return 0;
        ATTR(EGL_DMA_BUF_PLANE0_FD_EXT + i*3, obj->fd);
        ATTR(EGL_DMA_BUF_PLANE0_OFFSET_EXT + i*3, p->offset);
        ATTR(EGL_DMA_BUF_PLANE0_PITCH_EXT + i*3, p->pitch);
        uint64_t mod = obj->format_modifier;
        if (mod == UINT64_C(0x00ffffffffffffff)) continue; // DRM_FORMAT_MOD_INVALID
        if (!modifiers && mod) return 0;
        if (modifiers) {
            ATTR(EGL_DMA_BUF_PLANE0_MODIFIER_LO_EXT + i*2, mod);
            ATTR(EGL_DMA_BUF_PLANE0_MODIFIER_HI_EXT + i*2, mod >> 32);
        }
    }
#undef ATTR
    attrs[n] = EGL_NONE;
    return 1;
}
#undef XD_FOURCC

static SDL_Texture *dma_import(DmaAPI *api, SDL_Renderer *ren, AVFrame *src) {
    AVFrame *drm = av_frame_alloc();
    if (!drm) return NULL;
    drm->format = AV_PIX_FMT_DRM_PRIME;
    EGLint attrs[40];
    EGLImageKHR image = EGL_NO_IMAGE_KHR;
    if (av_hwframe_map(drm, src, AV_HWFRAME_MAP_READ | AV_HWFRAME_MAP_DIRECT) >= 0 &&
        dma_attributes((AVDRMFrameDescriptor *)drm->data[0], src, api->modifiers, attrs))
        image = api->create(api->display, EGL_NO_CONTEXT, EGL_LINUX_DMA_BUF_EXT, NULL, attrs);
    av_frame_free(&drm);
    if (!image) return NULL;
    SDL_Texture *texture = SDL_CreateTexture(ren, SDL_PIXELFORMAT_EXTERNAL_OES,
                                             SDL_TEXTUREACCESS_STATIC, src->width, src->height);
    int ok = 0;
    if (texture && !SDL_GL_BindTexture(texture, NULL, NULL)) {
        api->error();
        api->attach(GL_TEXTURE_EXTERNAL_OES, image);
        ok = api->error() == GL_NO_ERROR;
        SDL_GL_UnbindTexture(texture);
    }
    api->destroy(api->display, image);
    if (!ok && texture) SDL_DestroyTexture(texture);
    return ok ? texture : NULL;
}
