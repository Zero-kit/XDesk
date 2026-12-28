//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Metal/Metal.h>
#include <stdatomic.h>
#include <unistd.h>
#include "capture_darwin.h"

@protocol XDeskVirtualDisplayDesc
- (void)setName:(NSString *)name;
- (void)setMaxPixelsWide:(unsigned int)w;
- (void)setMaxPixelsHigh:(unsigned int)h;
- (void)setSizeInMillimeters:(CGSize)size;
- (void)setProductID:(unsigned int)pid;
- (void)setVendorID:(unsigned int)vid;
- (void)setSerialNum:(unsigned int)sn;
- (void)setQueue:(dispatch_queue_t)queue;
- (void)setRedPrimary:(CGPoint)pt;
- (void)setGreenPrimary:(CGPoint)pt;
- (void)setBluePrimary:(CGPoint)pt;
- (void)setWhitePoint:(CGPoint)pt;
@end

@protocol XDeskVirtualDisplayMode
- (instancetype)initWithWidth:(unsigned int)w height:(unsigned int)h refreshRate:(double)r;
@end

@protocol XDeskVirtualDisplaySettings
- (void)setHiDPI:(unsigned int)hiDPI;
- (void)setModes:(NSArray *)modes;
@end

@protocol XDeskVirtualDisplay
- (instancetype)initWithDescriptor:(id)descriptor;
- (BOOL)applySettings:(id)settings;
- (unsigned int)displayID;
@end

static NSLock *gDisplayLock = nil;
static id gVirtualDisplay = nil;
static uint32_t gVirtualDisplayID = 0;

static void initDisplayLock(void) {
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        gDisplayLock = [NSLock new];
    });
}

static int displayRefreshRateForID(CGDirectDisplayID did) {
    CGDisplayModeRef mode = CGDisplayCopyDisplayMode(did);
    if (mode != NULL) {
        double hz = CGDisplayModeGetRefreshRate(mode);
        CGDisplayModeRelease(mode);
        if (hz > 0) {
            return (int)llround(hz);
        }
    }
    if (@available(macOS 12.0, *)) {
        for (NSScreen *screen in [NSScreen screens]) {
            NSNumber *num = screen.deviceDescription[@"NSScreenNumber"];
            if (num != nil && (CGDirectDisplayID)num.unsignedIntValue == did) {
                NSInteger maxFps = screen.maximumFramesPerSecond;
                if (maxFps > 0) {
                    return (int)maxFps;
                }
            }
        }
    }
    return 0;
}

void xdesk_mac_gpu(char *buf, int size) {
    @autoreleasepool {
        id<MTLDevice> device = CGDirectDisplayCopyCurrentMetalDevice(CGMainDisplayID());
        if (device.name.length) snprintf(buf, size, "%s", device.name.UTF8String);
    }
}

int xdesk_mac_primary_refresh_rate(void) {
    return displayRefreshRateForID(CGMainDisplayID());
}

// WindowServer can initially choose 1080p even when the descriptor only
// advertises 4K. Select and verify the owned mode before starting capture.
static BOOL activateVirtualMode(CGDirectDisplayID did, int width, int height, int hz) {
    if (did == 0) return NO;
    int stable = 0;
    for (int i = 0; i < 32; i++) {
        usleep(100000);
        if (!CGDisplayIsActive(did) || CGDisplayVendorNumber(did) != 0x5844) continue;
        CGDisplayModeRef current = CGDisplayCopyDisplayMode(did);
        if (current == NULL) continue;
        BOOL matches = CGDisplayModeGetPixelWidth(current) == width &&
            CGDisplayModeGetPixelHeight(current) == height &&
            llround(CGDisplayModeGetRefreshRate(current)) == hz;
        CGDisplayModeRelease(current);
        if (matches) {
            if (++stable == 3) return YES;
            continue;
        }
        stable = 0;
        if (i % 4 != 0) continue;
        NSDictionary *options = @{(__bridge NSString *)kCGDisplayShowDuplicateLowResolutionModes:@YES};
        NSArray *available = CFBridgingRelease(CGDisplayCopyAllDisplayModes(did, (__bridge CFDictionaryRef)options));
        for (id option in available) {
            CGDisplayModeRef mode = (__bridge CGDisplayModeRef)option;
            if (CGDisplayModeGetPixelWidth(mode) == width && CGDisplayModeGetPixelHeight(mode) == height &&
                llround(CGDisplayModeGetRefreshRate(mode)) == hz) {
                if (CGDisplaySetDisplayMode(did, mode, NULL) == kCGErrorSuccess) break;
            }
        }
    }
    return NO;
}

uint32_t xdesk_mac_virtual_display_set(int enabled, int width, int height, int refresh_hz) {
    @autoreleasepool {
    initDisplayLock();
    [gDisplayLock lock];
    if (!enabled) {
        gVirtualDisplay = nil;
        gVirtualDisplayID = 0;
        [gDisplayLock unlock];
        return 0;
    }
    if (gVirtualDisplay != nil && gVirtualDisplayID != 0) {
        uint32_t existing = gVirtualDisplayID;
        [gDisplayLock unlock];
        return existing;
    }

    Class descCls = NSClassFromString(@"CGVirtualDisplayDescriptor");
    Class modeCls = NSClassFromString(@"CGVirtualDisplayMode");
    Class settingsCls = NSClassFromString(@"CGVirtualDisplaySettings");
    Class vdCls = NSClassFromString(@"CGVirtualDisplay");
    if (!descCls || !modeCls || !settingsCls || !vdCls) {
        [gDisplayLock unlock];
        NSLog(@"[xdesk-mac] CGVirtualDisplay classes unavailable on this macOS version");
        return 0;
    }

    if (width <= 0) width = 2560;
    if (height <= 0) height = 1440;
    if (refresh_hz <= 0) refresh_hz = 60;

    // WindowServer may choose the largest advertised mode regardless of
    // array order. Give each temporary display exactly one pixel mode.
    int maxW = width;
    int maxH = height;

    id<XDeskVirtualDisplay> vd = nil;
    for (int attempt = 0; attempt < 3; attempt++) {
        id<XDeskVirtualDisplayDesc> desc = (id<XDeskVirtualDisplayDesc>)[[descCls alloc] init];
        [desc setName:@"XDesk Virtual Display"];
        [desc setMaxPixelsWide:(unsigned int)maxW];
        [desc setMaxPixelsHigh:(unsigned int)maxH];
        [desc setSizeInMillimeters:CGSizeMake(600.0, 340.0)];
        [desc setProductID:0x0101];
        [desc setVendorID:0x5844];
        [desc setSerialNum:(unsigned int)((arc4random() & 0xFFFF) | 1)];
        [desc setRedPrimary:CGPointMake(0.64, 0.33)];
        [desc setGreenPrimary:CGPointMake(0.30, 0.60)];
        [desc setBluePrimary:CGPointMake(0.15, 0.06)];
        [desc setWhitePoint:CGPointMake(0.3127, 0.3290)];
        [desc setQueue:dispatch_get_main_queue()];

        vd = [(id<XDeskVirtualDisplay>)[vdCls alloc] initWithDescriptor:desc];
        if (vd != nil) {
            break;
        }
        usleep(300000);
    }
    if (vd == nil) {
        [gDisplayLock unlock];
        NSLog(@"[xdesk-mac] CGVirtualDisplay initWithDescriptor failed after retries");
        return 0;
    }

    BOOL applied = NO;
    for (int attempt = 0; attempt < 2; attempt++) {
        if (attempt == 1) {
            if (refresh_hz == 60) break;
            refresh_hz = 60;
        }
        id mode = [(id<XDeskVirtualDisplayMode>)[modeCls alloc] initWithWidth:(unsigned int)width height:(unsigned int)height refreshRate:(double)refresh_hz];
        if (!mode) continue;
        id<XDeskVirtualDisplaySettings> settings = (id<XDeskVirtualDisplaySettings>)[[settingsCls alloc] init];
        [settings setHiDPI:1];
        [settings setModes:@[mode]];
        applied = [vd applySettings:settings] && activateVirtualMode([vd displayID], width, height, refresh_hz);
        if (applied) break;
    }
    if (!applied) {
        [gDisplayLock unlock];
        NSLog(@"[xdesk-mac] CGVirtualDisplay applySettings failed");
        return 0;
    }

    gVirtualDisplayID = (uint32_t)[vd displayID];
    if (gVirtualDisplayID != 0) gVirtualDisplay = vd;
    uint32_t createdID = gVirtualDisplayID;
    [gDisplayLock unlock];
    NSLog(@"[xdesk-mac] created virtual display id=%u (%dx%d @ %dHz)", createdID, width, height, refresh_hz);
    return createdID;
    }
}

int xdesk_mac_list_displays(XDeskDisplayInfo *out, int max_count) {
    @autoreleasepool {
    if (out == NULL || max_count <= 0) {
        return 0;
    }
    CGDirectDisplayID ids[16];
    uint32_t count = 0;
    if (CGGetActiveDisplayList(16, ids, &count) != kCGErrorSuccess) {
        return -1;
    }
    CGDirectDisplayID mainID = CGMainDisplayID();
    int written = 0;
    initDisplayLock();
    [gDisplayLock lock];
    uint32_t virtualID = gVirtualDisplayID;
    [gDisplayLock unlock];
    int nonMainIdx = 2;
    for (uint32_t i = 0; i < count && written < max_count; i++) {
        CGDirectDisplayID did = ids[i];
        XDeskDisplayInfo info;
        memset(&info, 0, sizeof(info));
        info.id = (uint32_t)did;
        info.width = (int)CGDisplayPixelsWide(did);
        info.height = (int)CGDisplayPixelsHigh(did);
        info.refresh_rate = displayRefreshRateForID(did);
        info.is_main = (did == mainID) ? 1 : 0;
        info.is_virtual = (virtualID != 0 && did == (CGDirectDisplayID)virtualID) ? 1 : 0;
        if (info.is_virtual) {
            CGDisplayModeRef mode = CGDisplayCopyDisplayMode(did);
            if (mode != NULL) {
                info.width = (int)CGDisplayModeGetPixelWidth(mode);
                info.height = (int)CGDisplayModeGetPixelHeight(mode);
                info.refresh_rate = (int)llround(CGDisplayModeGetRefreshRate(mode));
                CGDisplayModeRelease(mode);
            }
            snprintf(info.name, sizeof(info.name), "XDesk 虚拟屏");
        } else if (info.is_main) {
            snprintf(info.name, sizeof(info.name), "主显示器");
        } else {
            snprintf(info.name, sizeof(info.name), "显示器 %d", nonMainIdx++);
        }
        out[written++] = info;
    }
    return written;
    }
}

void xdesk_init_display_events(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
        [NSApp finishLaunching];
    }
}

void xdesk_pump_display_events(void) {
    @autoreleasepool {
        NSEvent *event = [NSApp nextEventMatchingMask:NSEventMaskAny
                                            untilDate:[NSDate dateWithTimeIntervalSinceNow:0.2]
                                               inMode:NSDefaultRunLoopMode
                                              dequeue:YES];
        if (event) [NSApp sendEvent:event];
    }
}

static _Atomic(uint64_t) displayEpoch;
static void displayChanged(CGDirectDisplayID display, CGDisplayChangeSummaryFlags flags, void *context) {
    atomic_fetch_add(&displayEpoch, 1);
}
void xdesk_watch_displays(int enabled) {
    if (enabled) CGDisplayRegisterReconfigurationCallback(displayChanged, NULL);
    else CGDisplayRemoveReconfigurationCallback(displayChanged, NULL);
}
uint64_t xdesk_display_epoch(void) { return atomic_load(&displayEpoch); }
