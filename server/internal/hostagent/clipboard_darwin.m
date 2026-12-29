#import <AppKit/AppKit.h>
#import <Foundation/Foundation.h>
#import <ImageIO/ImageIO.h>
#include <stdlib.h>
#include <string.h>
#include "clipboard_darwin.h"

long xdesk_mac_clipboard_change_count(void) {
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) return 0;
        return (long)[pb changeCount];
    }
}

char *xdesk_mac_clipboard_read_text(void) {
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) return NULL;
        NSString *str = [pb stringForType:NSPasteboardTypeString];
        if (!str || [str length] == 0) return NULL;
        NSData *utf8 = [str dataUsingEncoding:NSUTF8StringEncoding];
        if (!utf8 || [utf8 length] == 0) return NULL;
        size_t n = (size_t)[utf8 length];
        char *buf = (char *)malloc(n + 1);
        if (!buf) return NULL;
        memcpy(buf, [utf8 bytes], n);
        buf[n] = '\0';
        return buf;
    }
}

int xdesk_mac_clipboard_write_text(const char *utf8) {
    if (!utf8) return 0;
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) return 0;
        NSString *str = [NSString stringWithUTF8String:utf8];
        if (!str) return 0;
        [pb clearContents];
        return [pb setString:str forType:NSPasteboardTypeString] ? 1 : 0;
    }
}

static CGImageRef copyBoundedTIFFImage(NSData *data, int maxBytes) {
    if (data.length == 0 || (maxBytes > 0 && data.length > (NSUInteger)maxBytes * 4)) return NULL;
    NSDictionary *options = @{(__bridge NSString *)kCGImageSourceShouldCache: @NO};
    CGImageSourceRef source = CGImageSourceCreateWithData((__bridge CFDataRef)data, (__bridge CFDictionaryRef)options);
    if (!source) return NULL;
    NSDictionary *properties = CFBridgingRelease(CGImageSourceCopyPropertiesAtIndex(source, 0, NULL));
    NSUInteger width = [properties[(__bridge NSString *)kCGImagePropertyPixelWidth] unsignedIntegerValue];
    NSUInteger height = [properties[(__bridge NSString *)kCGImagePropertyPixelHeight] unsignedIntegerValue];
    CGImageRef image = NULL;
    if (width > 0 && height > 0 && width <= 8192 && height <= 8192 && width * height <= (16u << 20)) {
        image = CGImageSourceCreateImageAtIndex(source, 0, (__bridge CFDictionaryRef)options);
    }
    CFRelease(source);
    return image;
}

uint8_t *xdesk_mac_clipboard_read_png(int max_bytes, int *out_len) {
    if (out_len) *out_len = 0;
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) return NULL;

        NSData *pngData = [pb dataForType:NSPasteboardTypePNG];
        if (!pngData || [pngData length] == 0) {
            NSData *tiffData = [pb dataForType:NSPasteboardTypeTIFF];
            CGImageRef image = copyBoundedTIFFImage(tiffData, max_bytes);
            if (image) {
                NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:image];
                CGImageRelease(image);
                if (rep) {
                    pngData = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
                }
            }
        }
        if (!pngData || [pngData length] == 0) return NULL;
        NSUInteger len = [pngData length];
        if (max_bytes > 0 && len > (NSUInteger)max_bytes) return NULL;

        uint8_t *buf = (uint8_t *)malloc(len);
        if (!buf) return NULL;
        memcpy(buf, [pngData bytes], len);
        if (out_len) *out_len = (int)len;
        return buf;
    }
}

int xdesk_mac_clipboard_write_png(const uint8_t *data, int len) {
    if (!data || len <= 0) return 0;
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) return 0;
        NSData *nsData = [NSData dataWithBytes:data length:(NSUInteger)len];
        if (!nsData) return 0;
        [pb clearContents];
        return [pb setData:nsData forType:NSPasteboardTypePNG] ? 1 : 0;
    }
}
