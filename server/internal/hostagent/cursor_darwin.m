#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>
#include <dispatch/dispatch.h>
#include <dlfcn.h>
#include <pthread.h>
#include <stdbool.h>
#include <stdatomic.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>
#include "cursor_darwin.h"

typedef int32_t (*xdesk_cgs_cursor_seed_fn)(void);

int32_t xdesk_mac_cursor_seed(void) {
    static dispatch_once_t once;
    static xdesk_cgs_cursor_seed_fn fn = NULL;
    dispatch_once(&once, ^{
        fn = (xdesk_cgs_cursor_seed_fn)dlsym(RTLD_DEFAULT, "CGSGetCurrentCursorSeed");
    });
    if (fn != NULL) {
        return fn();
    }
    return -1;
}

static uint8_t *captureCursorOnMain(int *out_w, int *out_h, int *out_hot_x, int *out_hot_y) {
    @autoreleasepool {
        @try {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
            NSCursor *cur = [NSCursor currentSystemCursor];
#pragma clang diagnostic pop
            if (!cur) return NULL;

            NSImage *img = [cur image];
            if (!img) return NULL;

            NSSize ptSize = [img size];
            if (ptSize.width <= 0 || ptSize.height <= 0) return NULL;

            int w = (int)llround(ptSize.width);
            int h = (int)llround(ptSize.height);
            if (w <= 0 || h <= 0) return NULL;
            if (w > 64) w = 64;
            if (h > 64) h = 64;

            NSPoint hot = [cur hotSpot];
            int hx = (int)llround(hot.x * ((double)w / ptSize.width));
            int hy = (int)llround(hot.y * ((double)h / ptSize.height));
            if (hx < 0) hx = 0;
            if (hx >= w) hx = w - 1;
            if (hy < 0) hy = 0;
            if (hy >= h) hy = h - 1;

            NSRect drawRect = NSMakeRect(0, 0, w, h);
            CGImageRef cgImg = [img CGImageForProposedRect:&drawRect context:nil hints:nil];
            if (!cgImg) return NULL;

            size_t byteCount = (size_t)w * (size_t)h * 4;
            uint8_t *buf = (uint8_t *)calloc(1, byteCount);
            if (!buf) return NULL;

            CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
            if (!cs) {
                free(buf);
                return NULL;
            }
            CGContextRef ctx = CGBitmapContextCreate(
                buf,
                (size_t)w,
                (size_t)h,
                8,
                (size_t)w * 4,
                cs,
                kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big
            );
            CGColorSpaceRelease(cs);
            if (!ctx) {
                free(buf);
                return NULL;
            }
            CGContextSetInterpolationQuality(ctx, kCGInterpolationHigh);
            CGContextDrawImage(ctx, CGRectMake(0, 0, (CGFloat)w, (CGFloat)h), cgImg);
            CGContextRelease(ctx);

            // Un-premultiply RGB so downstream PNG / Win32 / SDL2 receive straight-alpha RGBA.
            for (size_t i = 0; i < byteCount; i += 4) {
                uint8_t a = buf[i + 3];
                if (a < 255) {
                    for (size_t c = 0; c < 3; c++) {
                        buf[i + c] = xdesk_cursor_straight_channel(buf[i + c], a);
                    }
                }
            }

            if (out_w) *out_w = w;
            if (out_h) *out_h = h;
            if (out_hot_x) *out_hot_x = hx;
            if (out_hot_y) *out_hot_y = hy;
            return buf;
        } @catch (NSException *ex) {
            (void)ex;
            return NULL;
        }
    }
}

uint8_t *xdesk_mac_capture_cursor_rgba(int *out_w, int *out_h, int *out_hot_x, int *out_hot_y) {
    if (out_w) *out_w = 0;
    if (out_h) *out_h = 0;
    if (out_hot_x) *out_hot_x = 0;
    if (out_hot_y) *out_hot_y = 0;
    if (pthread_main_np()) return captureCursorOnMain(out_w, out_h, out_hot_x, out_hot_y);

    // Capture runs on the host's AppKit event loop. If the main thread is
    // busy or already shutting down, skip this sample instead of blocking
    // the input loop or piling up requests that outlive their callers.
    static atomic_bool pending;
    if (atomic_exchange(&pending, true)) return NULL;
    dispatch_semaphore_t ready = dispatch_semaphore_create(0);
    __block NSData *pixels = nil;
    __block int w = 0, h = 0, hx = 0, hy = 0;
    dispatch_async(dispatch_get_main_queue(), ^{
        uint8_t *buf = captureCursorOnMain(&w, &h, &hx, &hy);
        if (buf) {
            pixels = [NSData dataWithBytesNoCopy:buf length:(NSUInteger)w * (NSUInteger)h * 4 freeWhenDone:YES];
        }
        atomic_store(&pending, false);
        dispatch_semaphore_signal(ready);
    });
    if (dispatch_semaphore_wait(ready, dispatch_time(DISPATCH_TIME_NOW, 40 * NSEC_PER_MSEC)) != 0 || !pixels.length) {
        return NULL;
    }
    uint8_t *result = malloc(pixels.length);
    if (!result) return NULL;
    memcpy(result, pixels.bytes, pixels.length);
    if (out_w) *out_w = w;
    if (out_h) *out_h = h;
    if (out_hot_x) *out_hot_x = hx;
    if (out_hot_y) *out_hot_y = hy;
    return result;
}
