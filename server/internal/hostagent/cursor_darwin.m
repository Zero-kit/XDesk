#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>
#include <dlfcn.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>
#include "cursor_darwin.h"

typedef int32_t (*xdesk_cgs_cursor_seed_fn)(void);

int32_t xdesk_mac_cursor_seed(void) {
    static int inited = 0;
    static xdesk_cgs_cursor_seed_fn fn = NULL;
    if (!inited) {
        fn = (xdesk_cgs_cursor_seed_fn)dlsym(RTLD_DEFAULT, "CGSGetCurrentCursorSeed");
        inited = 1;
    }
    if (fn != NULL) {
        return fn();
    }
    return -1;
}

uint8_t *xdesk_mac_capture_cursor_rgba(int *out_w, int *out_h, int *out_hot_x, int *out_hot_y) {
    if (out_w) *out_w = 0;
    if (out_h) *out_h = 0;
    if (out_hot_x) *out_hot_x = 0;
    if (out_hot_y) *out_hot_y = 0;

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
                if (a > 0 && a < 255) {
                    buf[i + 0] = (uint8_t)((uint16_t)buf[i + 0] * 255 / a);
                    buf[i + 1] = (uint8_t)((uint16_t)buf[i + 1] * 255 / a);
                    buf[i + 2] = (uint8_t)((uint16_t)buf[i + 2] * 255 / a);
                } else if (a == 0) {
                    buf[i + 0] = 0;
                    buf[i + 1] = 0;
                    buf[i + 2] = 0;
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
