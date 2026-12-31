#ifndef XDESK_LIBYUV_LINUX_H
#define XDESK_LIBYUV_LINUX_H

#include <dlfcn.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

// Resolve libyuv's C ABI at runtime so the normal build and fallback do not
// depend on a system package. A successful handle lives for the process.
struct ArgbConstants;
typedef struct {
    int (*argb_to_nv12)(const uint8_t *, int, uint8_t *, int, uint8_t *, int,
                       const struct ArgbConstants *, int, int);
    const struct ArgbConstants *argb_bt709;
    int (*h444_to_abgr)(const uint8_t *, int, const uint8_t *, int,
                        const uint8_t *, int, uint8_t *, int, int, int);
} XDeskLibyuv;

static pthread_once_t xdesk_libyuv_once = PTHREAD_ONCE_INIT;
static XDeskLibyuv xdesk_libyuv;

static void xdesk_libyuv_load(void) {
    const char *enabled = getenv("XDESK_LINUX_LIBYUV");
#ifdef XDESK_LIBYUV_HOST
    // The in-process X11 Host is itself opt-in. The Viewer still requires
    // explicit selection because its 4:4:4 conversion has larger differences.
    if (enabled && *enabled && strcmp(enabled, "1") != 0) return;
#else
    if (!enabled || strcmp(enabled, "1") != 0) return;
#endif
    void *lib = dlopen("libyuv.so.0", RTLD_NOW | RTLD_LOCAL);
    // Alpine ships only the unversioned shared object.
    if (!lib) lib = dlopen("libyuv.so", RTLD_NOW | RTLD_LOCAL);
    if (!lib) return;
    xdesk_libyuv.argb_to_nv12 = dlsym(lib, "ARGBToNV12Matrix");
    xdesk_libyuv.argb_bt709 = dlsym(lib, "kArgbH709Constants");
    xdesk_libyuv.h444_to_abgr = dlsym(lib, "H444ToABGR");
    if (!xdesk_libyuv.argb_to_nv12 || !xdesk_libyuv.argb_bt709) {
        xdesk_libyuv.argb_to_nv12 = NULL;
        xdesk_libyuv.argb_bt709 = NULL;
    }
    if (!xdesk_libyuv.argb_to_nv12 && !xdesk_libyuv.h444_to_abgr) dlclose(lib);
}

static const XDeskLibyuv *xdesk_libyuv_api(void) {
    pthread_once(&xdesk_libyuv_once, xdesk_libyuv_load);
    return &xdesk_libyuv;
}

#endif
